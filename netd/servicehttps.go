package netd

// Tailscale Services on :443 (issue #749): a workload with both
// tailnet.service and tailnet.https serves its Service name on
// https://<svc>.<tailnet>.ts.net/ as well as on http://.
//
// Tailscale's serve would terminate that TLS itself, but then the backend
// sees a loopback caller. So tssvc intercepts the VIP's :443 as it does
// :80 (an empty serve-config handler, in-process delivery), and netd
// terminates TLS here with the certificate for the Service's FQDN from the
// node's own LocalAPI (lc.GetCertificate, the same source as the node's
// tailnet.https listener). Control lists the Service name in the host's
// CertDomains once the node hosts the Service, so the certificate is
// issued to each host on its own (checked on a real tailnet:
// TestRealServiceHTTPS).
//
//   - The handler is serveIngress, as on :80 and the node's :443: WhoIs on
//     the real caller with caps scoped to the VIP (tssvc.WhoIs, #155),
//     X-Forwarded-Proto: https (markTLS), so hostd sets cf.tw.https.
//   - Only names this node advertises with HTTPS get a certificate (SNI
//     decides); anything else fails the handshake.
//   - Withdraw, kill and close follow the :80 path: the advertisement (both
//     ports) goes, keep-alives stop, teardown closes the server.

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/internal/tssvc"
)

// ServiceOptions are how a node hosts one Tailscale Service.
type ServiceOptions struct {
	// HTTPS also serves the Service on :443 with its own certificate.
	HTTPS bool
}

// svcTLSState is an object's TLS server for Service flows on :443.
type svcTLSState struct {
	mu sync.Mutex
	hs *http.Server
	// certs: the certificate source per Service FQDN (lower case) that this
	// node advertises with HTTPS.
	certs map[string]func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	// prefetch cancels the certificate prefetch per FQDN.
	prefetch map[string]context.CancelFunc
}

// startServiceTLSLocked routes the node's Service flows on :443 to a TLS
// server with serveIngress's handler. o.mu must be held; o.svc is set.
func (o *Object) startServiceTLSLocked(ingress *http.Server) {
	cl := tssvc.NewConnListener(tssvc.Addr{Name: "service-tls:" + o.hostname})
	o.svc.Route(TailnetHTTPSPort, cl.Deliver)
	ln := tls.NewListener(&trackedListener{Listener: cl, o: o}, &tls.Config{
		GetCertificate: o.serviceCert,
		// HTTP/1.1 only, as on :80: upgrades (WebSockets) hijack the conn.
		NextProtos: []string{"http/1.1"},
		MinVersion: tls.VersionTLS12,
	})
	hs := &http.Server{Handler: ingress.Handler, ReadHeaderTimeout: ingress.ReadHeaderTimeout, ErrorLog: ingress.ErrorLog}
	hs.SetKeepAlivesEnabled(false) // until a Service is advertised
	s := &o.svcTLS
	s.mu.Lock()
	old := s.hs
	s.hs = hs
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	go hs.Serve(ln)
}

// serviceCert is the :443 server's GetCertificate: the certificate of the
// Service the client named (SNI), if this node serves it with HTTPS.
func (o *Object) serviceCert(hi *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := strings.ToLower(strings.TrimSuffix(hi.ServerName, "."))
	s := &o.svcTLS
	s.mu.Lock()
	get := s.certs[name]
	s.mu.Unlock()
	if get == nil {
		return nil, fmt.Errorf("no Tailscale Service with HTTPS named %q on this node", hi.ServerName)
	}
	return get(hi)
}

// serviceFQDN is name's MagicDNS name on o's tailnet ("svc:foo" →
// "foo.tailnet.ts.net"), "" before the node knows its own name.
func (o *Object) serviceFQDN(name string) string {
	o.mu.Lock()
	dns := trimDot(o.dnsName)
	o.mu.Unlock()
	_, suffix, ok := strings.Cut(dns, ".")
	if !ok || suffix == "" {
		return ""
	}
	return strings.ToLower(tssvc.Label(name) + "." + suffix)
}

// serviceTLSOn gets the certificate source for name's FQDN and adds it to
// the :443 server. It fails with CodeTailnetHTTPSUnavailable when the
// tailnet issues no certificates.
func (o *Object) serviceTLSOn(ctx context.Context, name string) error {
	fqdn := o.serviceFQDN(name)
	if fqdn == "" {
		return fmt.Errorf("netd: object %s has no MagicDNS name for %s", o.id, name)
	}
	o.mu.Lock()
	lc := o.lc
	o.mu.Unlock()
	certs := o.reg.cfg.HTTPSCert
	real := certs == nil
	if real {
		certs = tailnetCerts
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	getCert, err := certs(cctx, lc, fqdn)
	cancel()
	if err != nil {
		return err
	}
	s := &o.svcTLS
	s.mu.Lock()
	if s.certs == nil {
		s.certs = map[string]func(*tls.ClientHelloInfo) (*tls.Certificate, error){}
	}
	s.certs[fqdn] = getCert
	var pctx context.Context
	if real && s.prefetch[fqdn] == nil {
		if s.prefetch == nil {
			s.prefetch = map[string]context.CancelFunc{}
		}
		pctx, s.prefetch[fqdn] = context.WithCancel(context.Background())
	}
	s.mu.Unlock()
	if pctx != nil {
		// The Service name's first certificate takes 30–100 s; control
		// adds the name to this node's CertDomains a moment after the
		// advertisement, and PrefetchCert retries until then.
		PrefetchCert(pctx, lc, fqdn, o.reg.log.With("object", o.id, "service", name))
	}
	return nil
}

// serviceTLSOff drops name's certificate: handshakes for it fail.
func (o *Object) serviceTLSOff(name string) {
	fqdn := o.serviceFQDN(name)
	s := &o.svcTLS
	s.mu.Lock()
	delete(s.certs, fqdn)
	stop := s.prefetch[fqdn]
	delete(s.prefetch, fqdn)
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// setServiceTLSKeepAlives mirrors svcHTTP's keep-alive state (service.go).
func (o *Object) setServiceTLSKeepAlives(on bool) {
	s := &o.svcTLS
	s.mu.Lock()
	hs := s.hs
	s.mu.Unlock()
	if hs != nil {
		hs.SetKeepAlivesEnabled(on)
	}
}

// ServiceHTTPS reports whether o serves Service name on :443.
func (o *Object) ServiceHTTPS(name string) bool {
	fqdn := o.serviceFQDN(name)
	s := &o.svcTLS
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.certs[fqdn] != nil
}

// closeServiceTLS is teardown's: close the server, forget every name and
// stop the prefetches.
func (o *Object) closeServiceTLS() {
	s := &o.svcTLS
	s.mu.Lock()
	hs, stops := s.hs, s.prefetch
	s.hs, s.certs, s.prefetch = nil, nil, nil
	s.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
	if hs != nil {
		hs.Close()
	}
}
