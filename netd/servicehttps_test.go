package netd_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/tssvc"
	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/client/local"
)

// TestServiceHTTPS (#749): a node advertising a Tailscale Service with
// HTTPS terminates TLS for the VIP's :443 itself, with the certificate for
// the Service's FQDN, so the upstream sees an https request with the
// caller's real identity (not a loopback serve proxy). Re-advertising
// without HTTPS closes :443 and keeps :80; withdraw closes both.
func TestServiceHTTPS(t *testing.T) {
	const svc, vip = "svc:sechello", "100.99.0.14"
	fqdn := tssvc.Label(svc) + "." + nettest.MagicDNSDomain
	cert, pool := selfSigned(t, fqdn)
	var mu sync.Mutex
	var asked []string
	var seen []httpsSeen
	e := startEnvWith(t, func(c *netd.Config) {
		c.HTTPSCert = func(_ context.Context, _ *local.Client, name string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			mu.Lock()
			asked = append(asked, name)
			mu.Unlock()
			return func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &cert, nil }, nil
		}
		c.Upstream = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var blob netd.CFBlob
			json.Unmarshal([]byte(r.Header.Get(netd.HeaderCF)), &blob)
			mu.Lock()
			seen = append(seen, httpsSeen{proto: r.Header.Get("X-Forwarded-Proto"), caller: blob.Tailscale.Caller.NodeID, tls: r.TLS != nil})
			mu.Unlock()
			io.WriteString(w, "ok")
		})
	}, "a")
	ctx := context.Background()
	clientID := selfID(t, e.client)
	alc, err := e.reg.Get("a").Server().LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := nettest.AcceptRoutes(ctx, e.client.LC); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.AdvertiseServiceWith(ctx, "a", svc, netd.ServiceOptions{HTTPS: true}); err != nil {
		t.Fatalf("advertise: %v", err)
	}
	mu.Lock()
	if len(asked) != 1 || asked[0] != fqdn {
		t.Errorf("HTTPSCert asked for %q, want the Service's FQDN %q", asked, fqdn)
	}
	mu.Unlock()
	if !e.reg.Get("a").ServiceHTTPS(svc) {
		t.Fatal("ServiceHTTPS false after advertising with HTTPS")
	}
	if err := e.ctl.HostService(ctx, alc, svc, vip); err != nil {
		t.Fatal(err)
	}
	if err := nettest.WaitDNSRecord(ctx, e.client.LC, vip); err != nil {
		t.Fatal(err)
	}
	last := func() httpsSeen {
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 {
			t.Fatal("nothing reached upstream")
		}
		return seen[len(seen)-1]
	}
	client := func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: e.client.Dial, TLSClientConfig: &tls.Config{RootCAs: pool}, DisableKeepAlives: true}}
	}
	get := func(hc *http.Client, u string, hdr http.Header) (*http.Response, string, error) {
		var raddr string
		req, _ := http.NewRequest("GET", u, nil)
		for k, v := range hdr {
			req.Header[k] = v
		}
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
			raddr = i.Conn.RemoteAddr().String()
		}}))
		resp, err := hc.Do(req)
		if err != nil {
			return nil, "", err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return resp, raddr, errString(resp.Status)
		}
		return resp, raddr, nil
	}
	httpsURL, httpURL := "https://"+fqdn+"/", "http://"+fqdn+"/"

	t.Run("TLSOnVIPKeepsCaller", func(t *testing.T) {
		var resp *http.Response
		var raddr string
		eventually(t, 20*time.Second, func() (err error) {
			resp, raddr, err = get(client(5*time.Second), httpsURL, http.Header{"X-Forwarded-Proto": {"gopher"}})
			return err
		})
		if raddr != vip+":443" {
			t.Fatalf("served from %s, not the VIP %s:443", raddr, vip)
		}
		if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 || resp.TLS.PeerCertificates[0].Subject.CommonName != fqdn {
			t.Fatalf("TLS state %+v: want the Service's certificate", resp.TLS)
		}
		if got := last(); got.proto != "https" || !got.tls || got.caller != clientID {
			t.Fatalf("upstream saw %+v; want proto https over TLS from caller %s", got, clientID)
		}
		// :80 on the VIP still serves, without the https mark.
		if _, _, err := get(client(5*time.Second), httpURL, http.Header{"X-Forwarded-Proto": {"https"}}); err != nil {
			t.Fatal(err)
		}
		if got := last(); got.proto != "" || got.tls || got.caller != clientID {
			t.Fatalf(":80 upstream saw %+v", got)
		}
	})

	t.Run("WrongSNIRefused", func(t *testing.T) {
		c := client(5 * time.Second)
		c.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "other." + nettest.MagicDNSDomain, InsecureSkipVerify: true}
		if _, _, err := get(c, httpsURL, nil); err == nil || !strings.Contains(err.Error(), "tls") {
			t.Fatalf("handshake for a name the node doesn't serve: %v, want a TLS error", err)
		}
	})

	t.Run("HTTPSOffKeeps80", func(t *testing.T) {
		if err := e.reg.AdvertiseServiceWith(ctx, "a", svc, netd.ServiceOptions{}); err != nil {
			t.Fatal(err)
		}
		if e.reg.Get("a").ServiceHTTPS(svc) {
			t.Fatal("ServiceHTTPS true after re-advertising without HTTPS")
		}
		eventually(t, 20*time.Second, func() error {
			if _, _, err := get(client(2*time.Second), httpsURL, nil); err == nil {
				return errString(":443 still answering")
			}
			return nil
		})
		if _, _, err := get(client(5*time.Second), httpURL, nil); err != nil {
			t.Fatalf(":80 after turning HTTPS off: %v", err)
		}
		// And back on.
		if err := e.reg.AdvertiseServiceWith(ctx, "a", svc, netd.ServiceOptions{HTTPS: true}); err != nil {
			t.Fatal(err)
		}
		eventually(t, 20*time.Second, func() error { _, _, err := get(client(5*time.Second), httpsURL, nil); return err })
	})

	t.Run("WithdrawCloses443", func(t *testing.T) {
		if err := e.reg.WithdrawService(ctx, "a", svc); err != nil {
			t.Fatal(err)
		}
		if e.reg.Get("a").ServiceHTTPS(svc) {
			t.Fatal("ServiceHTTPS true after withdraw")
		}
		eventually(t, 20*time.Second, func() error {
			for _, u := range []string{httpsURL, httpURL} {
				if _, _, err := get(client(2*time.Second), u, nil); err == nil {
					return errString(u + " still answering")
				}
			}
			return nil
		})
	})
}

// TestServiceHTTPSUnavailable: on a tailnet without HTTPS certificates,
// advertising with HTTPS fails with tailnet_https_unavailable and
// advertises nothing.
func TestServiceHTTPSUnavailable(t *testing.T) {
	e := startEnvWith(t, func(c *netd.Config) {
		c.HTTPSCert = func(context.Context, *local.Client, string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			return nil, netd.ErrNoTailnetCerts("this tailnet issues no HTTPS certificates")
		}
	}, "a")
	err := e.reg.AdvertiseServiceWith(context.Background(), "a", "svc:nocert", netd.ServiceOptions{HTTPS: true})
	if ne, ok := netd.AsError(err); !ok || ne.Code != netd.CodeTailnetHTTPSUnavailable {
		t.Fatalf("advertise with HTTPS on a tailnet without certificates: %v; want %s", err, netd.CodeTailnetHTTPSUnavailable)
	}
	if got := e.reg.Get("a").Info().Services; len(got) != 0 {
		t.Fatalf("advertised %v after the refusal", got)
	}
}
