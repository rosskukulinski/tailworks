package hostd

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/upstreamtest"
)

// TestNodeIngressHeaderCap (#1115): a Node app's ingress proxy, on the
// transport startNode gives it (nodeTransport), passes on an answer whose
// headers are netd.UpstreamHeaderMax long and answers one over it with
// upstream_unavailable, closing that connection.
func TestNodeIngressHeaderCap(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "tw-hdr") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "app.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	closed := upstreamtest.Serve(ln)
	tr := nodeTransport(dialSock(sock, nil))
	t.Cleanup(tr.CloseIdleConnections)
	inst := &instance{w: &workload{name: "hdr"}, node: &nodeProc{key: []byte("k")}}
	ingress := (&Host{}).nodeIngress(inst, tr)
	upstreamtest.CheckCap(t, closed, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(netd.HeaderCF, `{"tailscale":{"caller":{"nodeId":"n1"}}}`) // netd's, as it routes a caller here
		ingress.ServeHTTP(w, r)
	}))
}

// TestContainerPortHeaderCap (#1115): a container's port proxy
// (getTcpPort(p).fetch()) passes on an answer whose headers are
// netd.UpstreamHeaderMax long and answers one over it with
// upstream_unavailable, closing that connection. Not not_listening: the
// container listens, and answered.
func TestContainerPortHeaderCap(t *testing.T) {
	t.Parallel()
	h, procs := ctrHost(t, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	closed := upstreamtest.Serve(ln)
	procs.Ports = map[uint16]string{8080: ln.Addr().String()}
	inst := ctrInst(h, "t", "w")
	if err := ctrStart(t, h, inst, "c", startReq{}); err != nil {
		t.Fatal(err)
	}
	k := ctrKey{"t", "w", "Box", "c"}
	upstreamtest.CheckCap(t, closed, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ctr.servePort(w, r, k, 8080, r.URL.Path)
	}))
}
