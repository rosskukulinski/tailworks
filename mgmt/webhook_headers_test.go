package mgmt

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

// webhookCountingConn counts the bytes mgmt reads of a connection.
type webhookCountingConn struct {
	net.Conn
	read *atomic.Int64
}

func (c webhookCountingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// TestWebhookHeaderCap (#1122): mgmt reads at most answerHeaderMax of a
// webhook's answer's headers (net/http's default is 10 MiB), whatever
// the tenant's server sends. An answer with 1 MiB of headers is a failed
// delivery, reported with net/http's error, which names the cap; one with
// 32 KiB of headers is delivered.
func TestWebhookHeaderCap(t *testing.T) {
	t.Parallel()
	var pad atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pad", strings.Repeat("x", int(pad.Load())))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	var read atomic.Int64
	e := newTestEnvWith(t, func(c *Config) {
		// A tailnet webhook, so the test can count what mgmt reads.
		c.TailnetSelf = func(context.Context) ([]netip.Prefix, error) {
			return []netip.Prefix{netip.MustParsePrefix("100.111.0.1/32")}, nil
		}
		c.TailnetResolve = func(_ context.Context, host string) ([]netip.Addr, error) {
			if host == "chat-bot" {
				return []netip.Addr{netip.MustParseAddr("100.111.0.2")}, nil
			}
			return nil, errors.New("no such host")
		}
		c.TailnetOnlyDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			if err != nil {
				return nil, err
			}
			return webhookCountingConn{Conn: c, read: &read}, nil
		}
	})
	const u = "http://chat-bot/hook"

	pad.Store(32 << 10)
	if res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent); !res.Delivered || res.Status != 200 {
		t.Fatalf("headers of 32 KiB: %+v; want delivered", res)
	}

	pad.Store(1 << 20)
	read.Store(0)
	res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent)
	if res.Delivered || res.Status != 0 || res.Error == webhookRefused || !strings.Contains(res.Error, "server response headers exceeded 65536 bytes") {
		t.Fatalf("headers of 1 MiB: %+v; want a failed delivery naming the cap (65536 bytes)", res)
	}
	t.Logf("headers of 1 MiB: %s", res.Error)
	if n := read.Load(); n > answerHeaderMax+4<<10 {
		t.Errorf("headers of 1 MiB: mgmt read %d bytes of the connection, want at most about %d", n, answerHeaderMax)
	}
}
