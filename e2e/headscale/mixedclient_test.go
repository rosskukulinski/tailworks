//go:build e2eheadscale

package headscale_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/policy"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestMixedClient is the mixed-client gate (#912; `make e2e-mixed-client`):
// a stock Tailscale client, the tailscaled a user installs
// (stock-client.txt), and a tsnet node built from go.mod's tailscale.com,
// as every tailworks node is, exchange traffic in both directions on the
// pinned Headscale:
//
//   - stock -> tailworks: the client GETs the node's HTTP echo and is named
//     as the verified caller (WhoIs);
//   - tailworks -> stock: the node opens a TCP connection to the client (a
//     HEAD to its peerapi over WireGuard, what `tailscale ping --peerapi`
//     does), so our side initiates that handshake.
//
// Both fail on a handshake timeout with the peer's `tailscale status` line,
// where `rx 0` is #738's signature: the nodes see each other and answer
// disco pings, but no WireGuard handshake completes. TestTwUp's
// stock-client step is the same check against a deployed workload; this
// test needs no tw binaries or workerd, so it is the one a tailscale.com
// bump runs (docs/RELEASING.md). It prints both versions.
func TestMixedClient(t *testing.T) {
	hs := startServer(t)
	if hs.container == "" {
		t.Skip("external Headscale (TW_HEADSCALE_URL): the stock client joins the suite's own server only")
	}
	ctx := ctxT(t, 8*time.Minute)

	// The test tag, owned by tag:tw, and the grant that lets a user's device
	// (autogroup:member, which the stock client joins as) reach it.
	s := policy.Headscale(policy.InfraSnippet(7474))
	s.TagOwners[TestTag] = []string{"tag:tw"}
	s.Grants = append(s.Grants, map[string]any{"src": []string{"autogroup:member"}, "dst": []string{TestTag}, "ip": []string{"tcp:80"}})
	if _, err := policy.ApplyWith(ctx, hs.Client, s, policy.Options{Headscale: true, AllowTags: []string{TestTag}, AllowSrcs: []string{"autogroup:member"}}); err != nil {
		t.Fatal(err)
	}

	node := joinClient(t, ctx, hs, "tw-e2e-mixed")
	if err := node.ServeEcho(); err != nil {
		t.Fatal(err)
	}
	self, err := node.LC.StatusWithoutPeers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("tailworks side: tsnet node %s (%s) built from tailscale.com %s, capability version %d",
		self.Self.DNSName, node.IP4, tailscaleModuleVersion(), tailcfg.CurrentCapabilityVersion)

	for i, image := range StockClientImages(t) {
		_, version, _ := strings.Cut(image, ":")
		t.Run("stock-client-"+version, func(t *testing.T) {
			name := fmt.Sprintf("tw-e2e-mixed%d-%s", i, strings.TrimPrefix(hs.container, "tw-e2e-hs-"))
			c := startStockClient(t, ctx, hs, image, name)
			t.Logf("versions: tailworks side tailscale.com %s (capability version %d); stock client %s runs tailscale %s",
				tailscaleModuleVersion(), tailcfg.CurrentCapabilityVersion, image, c.version(ctx))

			// stock -> tailworks.
			var rep nettest.EchoReply
			b := c.get(ctx, self.Self.DNSName)
			if err := json.Unmarshal(b, &rep); err != nil || rep.Caller.NodeID != c.nodeID {
				t.Fatalf("the node answered the stock client with %s; want the verified caller %s", b, c.nodeID)
			}
			t.Logf("PASS stock client -> tailworks node: HTTP answered, caller nodeId %s", rep.Caller.NodeID)

			// tailworks -> stock.
			checkNodeReachesStock(t, ctx, node, c)
		})
	}
}

// checkNodeReachesStock: the tailworks-side node opens a TCP connection to
// the stock client within stockClientTimeout: a HEAD to the client's
// peerapi over WireGuard (`tailscale ping --peerapi`), which every
// tailscaled serves to its netmap peers whatever the policy says, so no
// grant to a user's device is needed. Our side initiates this handshake.
func checkNodeReachesStock(t *testing.T, ctx context.Context, node *nettest.Node, c *stockClient) {
	t.Helper()
	st, err := c.status(ctx)
	if err != nil {
		t.Fatalf("stock client %s: tailscale status: %v", c.name, err)
	}
	var ip netip.Addr
	for _, a := range st.Self.TailscaleIPs {
		if p, err := netip.ParseAddr(a); err == nil && p.Is4() {
			ip = p
		}
	}
	if !ip.IsValid() {
		t.Fatalf("stock client %s has no IPv4 among its Tailscale IPs %v", c.name, st.Self.TailscaleIPs)
	}
	wctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := node.WaitPeers(wctx, ip.String()); err != nil {
		t.Fatalf("the stock client %s is not in the node's netmap: %v", ip, err)
	}
	var last string
	dl := time.Now().Add(stockClientTimeout)
	for time.Now().Before(dl) {
		pctx, pcancel := context.WithTimeout(ctx, 15*time.Second)
		res, err := node.LC.Ping(pctx, ip, tailcfg.PingPeerAPI)
		pcancel()
		switch {
		case err != nil:
			last = err.Error()
		case res.Err != "":
			last = res.Err
		default:
			t.Logf("PASS tailworks node -> stock client: peerapi HEAD %s answered in %.0f ms", res.PeerAPIURL, res.LatencySeconds*1000)
			return
		}
		time.Sleep(time.Second)
	}
	line := "(no line for the client)"
	if s, err := node.LC.Status(ctx); err == nil {
		for _, p := range s.Peer {
			for _, a := range p.TailscaleIPs {
				if a == ip {
					line = fmt.Sprintf("%s tx %d rx %d, last handshake %v, cur addr %q, relay %q",
						p.DNSName, p.TxBytes, p.RxBytes, p.LastHandshake.UTC().Format(time.RFC3339), p.CurAddr, p.Relay)
				}
			}
		}
	}
	t.Fatalf("the tailworks node (tailscale.com %s) got no TCP answer from the stock client %s (%s) in %v: %s\n"+
		"the node's `tailscale status` view of the client: %s\n"+
		"`rx 0` there means WireGuard handshakes never complete (#738). If tailscale.com in go.mod moved to another "+
		"minor, move e2e/headscale/stock-client.txt with it (Headscale v0.29.7 breaks across minors); otherwise "+
		"the tailscale.com bump breaks stock clients",
		tailscaleModuleVersion(), c.image, ip, stockClientTimeout, last, line)
}

// tailscaleModuleVersion is the tailscale.com this test binary, and so every
// tailworks node, is built from: go.mod's pin.
func tailscaleModuleVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, d := range bi.Deps {
		if d.Path != "tailscale.com" {
			continue
		}
		if d.Replace != nil {
			return d.Replace.Version + " (replacing " + d.Version + ")"
		}
		return d.Version
	}
	return "unknown"
}
