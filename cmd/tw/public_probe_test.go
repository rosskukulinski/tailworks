package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDialTLSAnyFallsBack: an address that can't be reached (as Funnel's
// IPv6 address is from an IPv4-only machine) doesn't fail the probe when a
// later one answers.
func TestDialTLSAnyFallsBack(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	cfg := &tls.Config{ServerName: "example.com", RootCAs: pool}

	// The server listens on 127.0.0.1 only, so ::1 refuses (or, with no
	// IPv6, is unreachable): the order a Funnel name's AAAA-then-A answer
	// gives an IPv4-only machine.
	c, err := dialTLSAny(context.Background(), []string{"::1", "127.0.0.1"}, port, cfg)
	if err != nil {
		t.Fatalf("dialTLSAny: %v", err)
	}
	c.Close()

	_, err = dialTLSAny(context.Background(), []string{"::1"}, port, cfg)
	if err == nil || !strings.Contains(err.Error(), "::1: ") {
		t.Fatalf("only a dead address: err %v, want it named", err)
	}
}
