package netd_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/upstreamtest"
)

// TestUnixUpstreamHeaderCap (#1115): UnixUpstream, the proxy to workerd,
// passes on an answer whose headers are netd.UpstreamHeaderMax long and
// answers one over it with upstream_unavailable, closing that connection.
func TestUnixUpstreamHeaderCap(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "tw-hdr") // short: unix socket paths are length-limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "ingress.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	upstreamtest.CheckCap(t, upstreamtest.Serve(ln), netd.UnixUpstream(sock))
}

// TestUpstreamHeadersOver (#1115): UpstreamHeadersOver knows net/http's
// refusal of an answer over MaxResponseHeaderBytes, and only that.
func TestUpstreamHeadersOver(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	upstreamtest.Serve(ln)
	tr := &http.Transport{MaxResponseHeaderBytes: netd.UpstreamHeaderMax}
	t.Cleanup(tr.CloseIdleConnections)
	roundTrip := func(url string) error {
		req, _ := http.NewRequest("GET", url, nil)
		resp, err := tr.RoundTrip(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		return err
	}

	over := roundTrip("http://" + ln.Addr().String() + upstreamtest.Path(netd.UpstreamHeaderMax+1))
	if !netd.UpstreamHeadersOver(over) {
		t.Fatalf("an answer over the cap: %v; UpstreamHeadersOver says no", over)
	}
	if err := roundTrip("http://" + ln.Addr().String() + upstreamtest.Path(netd.UpstreamHeaderMax)); err != nil {
		t.Fatalf("an answer at the cap: %v", err)
	}
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead.Close() // nothing listens there now
	refused := roundTrip("http://" + dead.Addr().String() + "/")
	for _, err := range []error{nil, io.EOF, context.DeadlineExceeded, errors.New("net/http: timeout awaiting response headers"), refused} {
		if netd.UpstreamHeadersOver(err) {
			t.Errorf("UpstreamHeadersOver(%v) = true, want false", err)
		}
	}
}
