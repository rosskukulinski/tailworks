package netd_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/upstreamtest"
)

// TestEgressHeaderCap (#1122): a Worker's fetch() reads at most
// netd.UpstreamHeaderMax of an answer's headers. Through the egress
// proxy, an answer whose head is exactly the cap passes whole, and one
// byte more is dial_failed (502) with a detail that names the cap, on a
// connection the object's transport then closes. Through a real Worker,
// fetch() resolves to that 502.
func TestEgressHeaderCap(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	closed := upstreamtest.Serve(ln)
	const host = "big.example.com"
	e := startEnvWith(t, func(c *netd.Config) {
		c.Internet = &netd.InternetConfig{
			Resolve: func(ctx context.Context, h string) ([]netip.Addr, error) {
				if h != host {
					return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
				}
				return []netip.Addr{netip.MustParseAddr("203.0.113.30")}, nil
			},
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
			},
		}
	}, "a")

	t.Run("EgressProxy", func(t *testing.T) {
		eh := e.reg.EgressHandler()
		// As hostd's egress entrypoint sends a Worker's fetch(): an
		// absolute URL, attributed to the object.
		proxy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			out := r.Clone(r.Context())
			out.URL, _ = url.Parse("http://" + host + r.URL.Path)
			out.Host = host
			out.RequestURI = ""
			out.Header.Set(netd.HeaderObject, "a")
			eh.ServeHTTP(w, out)
		})
		upstreamtest.CheckCapCode(t, closed, proxy, netd.CodeDialFailed)
	})

	t.Run("WorkerFetch", func(t *testing.T) {
		u := "http://" + host + upstreamtest.Path(netd.UpstreamHeaderMax+1)
		code, h, b := e.get("http://"+e.objIP["a"]+"/egress?url="+url.QueryEscape(u), nil)
		var er netd.Error
		json.Unmarshal(b, &er)
		if code != http.StatusBadGateway || h.Get(netd.HeaderError) != netd.CodeDialFailed || er.Code != netd.CodeDialFailed {
			t.Fatalf("a Worker's fetch() of an answer over the cap: %d %q %.300s; want 502 %s", code, h.Get(netd.HeaderError), b, netd.CodeDialFailed)
		}
		if !strings.Contains(er.Detail, strconv.Itoa(netd.UpstreamHeaderMax)) {
			t.Errorf("the detail %q doesn't name the cap (%d bytes)", er.Detail, netd.UpstreamHeaderMax)
		}
	})
}
