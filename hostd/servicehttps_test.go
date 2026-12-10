package hostd_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/client/local"
)

// svcTLSEchoJS answers with the URL, the forwarded proto and the caller.
const svcTLSEchoJS = `export default {
  async fetch(req) {
    return Response.json({
      url: req.url,
      proto: req.headers.get("x-forwarded-proto"),
      caller: req.cf?.tailscale?.caller?.nodeId ?? null,
    });
  },
};
`

func svcTLSApp(name string, https bool) map[string][]byte {
	files := tlsApp(name, https)
	files["index.js"] = []byte(svcTLSEchoJS)
	return files
}

// TestWorkloadServiceHTTPS (#749): a workload with tailnet.service and
// tailnet.https is served on its Service VIP's :443, TLS terminated by
// tailworks with the Service's certificate: the Worker sees an https://
// request.url and the real caller. A redeploy without https closes :443 on
// the VIP and keeps :80; a failing health probe withdraws both ports.
func TestWorkloadServiceHTTPS(t *testing.T) {
	t.Parallel()
	cert, pool := testCert(t)
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.TailnetHTTPSCert = func(_ context.Context, _ *local.Client, name string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			return func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert, nil }, nil
		}
	})
	e := s.e
	ctx := context.Background()
	const app, svc, vip = "svctls", "svc:svctls-svc", "100.99.1.14"
	fqdn := "svctls-svc." + nettest.MagicDNSDomain
	e.FM.SetService(app, svc)
	wl := e.WaitActive(app, e.DeployFiles(svcTLSApp(app, true), app), 90*time.Second)

	svcStatus := func() *hostd.ServiceStatus {
		for _, w := range e.Host.Status().Workloads {
			if w.Workload == app {
				return w.Service
			}
		}
		return nil
	}
	waitService := func(what string, ok func(*hostd.ServiceStatus) bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !ok(svcStatus()) {
			if time.Now().After(deadline) {
				t.Fatalf("service never %s: %+v", what, svcStatus())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitService("advertised with https", func(ss *hostd.ServiceStatus) bool { return ss != nil && ss.Advertised && ss.HTTPS })

	if err := s.ctl.HostServiceByName(wl.Hostname, svc, vip); err != nil {
		t.Fatal(err)
	}
	if err := nettest.AcceptRoutes(ctx, s.client.LC); err != nil {
		t.Fatal(err)
	}
	if err := nettest.WaitDNSRecord(ctx, s.client.LC, vip); err != nil {
		t.Fatal(err)
	}
	call := func(scheme string) (map[string]any, string, error) {
		hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: s.client.Dial,
			TLSClientConfig: &tls.Config{RootCAs: pool}, DisableKeepAlives: true}}
		var raddr string
		req, _ := http.NewRequest("GET", scheme+"://"+fqdn+"/a?b=1", nil)
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
			raddr = i.Conn.RemoteAddr().String()
		}}))
		resp, err := hc.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, raddr, fmt.Errorf("%d %s: %w", resp.StatusCode, b, err)
		}
		return m, raddr, nil
	}
	eventually := func(what string, f func() error) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			err := f()
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v", what, err)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	var r map[string]any
	var raddr string
	eventually("https via the Service", func() (err error) { r, raddr, err = call("https"); return err })
	if raddr != vip+":443" {
		t.Fatalf("served from %s, not the Service VIP %s:443", raddr, vip)
	}
	if r["url"] != "https://"+fqdn+"/a?b=1" || r["proto"] != "https" || r["caller"] != s.clientID {
		t.Fatalf("through the VIP's :443 the Worker saw %v; want an https:// url and caller %s", r, s.clientID)
	}
	if h, _, err := call("http"); err != nil || h["url"] != "http://"+fqdn+"/a?b=1" || h["caller"] != s.clientID {
		t.Fatalf("through the VIP's :80: %v %v", h, err)
	}

	// Redeploy without https: the VIP's :443 closes, :80 serves on.
	e.WaitActive(app, e.DeployFiles(svcTLSApp(app, false), app), 90*time.Second)
	waitService("re-advertised without https", func(ss *hostd.ServiceStatus) bool { return ss != nil && ss.Advertised && !ss.HTTPS })
	eventually(":443 closed", func() error {
		if _, _, err := call("https"); err == nil {
			return fmt.Errorf("still answering")
		}
		return nil
	})
	if h, _, err := call("http"); err != nil || !strings.HasPrefix(h["url"].(string), "http://") {
		t.Fatalf(":80 after turning https off: %v %v", h, err)
	}

	// And on again; then a redeploy without the Service withdraws both.
	e.WaitActive(app, e.DeployFiles(svcTLSApp(app, true), app), 90*time.Second)
	waitService("re-advertised with https", func(ss *hostd.ServiceStatus) bool { return ss != nil && ss.Advertised && ss.HTTPS })
	eventually("https again", func() error { _, _, err := call("https"); return err })
	e.FM.SetService(app, "")
	e.WaitActive(app, e.DeployFiles(svcTLSApp(app, true), app), 90*time.Second)
	waitService("withdrawn", func(ss *hostd.ServiceStatus) bool { return ss == nil })
	eventually("both ports closed", func() error {
		for _, scheme := range []string{"https", "http"} {
			if _, _, err := call(scheme); err == nil {
				return fmt.Errorf("%s still answering", scheme)
			}
		}
		return nil
	})
}
