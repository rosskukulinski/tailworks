package nettest

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/tailcfg"
)

// TestDeleteNodeFreesName: a node created again under a deleted node's
// hostname is the only peer with that MagicDNS name (issue #722).
func TestDeleteNodeFreesName(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	ctl, err := StartControl()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	dir := t.TempDir()
	newNode := func(host, sub string) *Node {
		n, err := NewNode(context.Background(), ctl.URL, DummyKey, host, filepath.Join(dir, sub))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	client := newNode("ttest-client", "client")
	defer client.Close()
	const name = "ttest-redeploy." + MagicDNSDomain + "."
	// peers returns the addresses client's netmap has for name.
	peers := func() []string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := client.LC.Status(ctx)
		if err != nil {
			return nil
		}
		var ips []string
		for _, p := range st.Peer {
			if strings.EqualFold(p.DNSName, name) && len(p.TailscaleIPs) > 0 {
				ips = append(ips, p.TailscaleIPs[0].String())
			}
		}
		return ips
	}
	// waitFor polls until name resolves to exactly want (a real tailnet's
	// netmap update; the deadline is generous for a loaded runner).
	waitFor := func(want string) {
		t.Helper()
		dl := time.Now().Add(30 * time.Second)
		for {
			got := peers()
			if len(got) == 1 && got[0] == want {
				return
			}
			if time.Now().After(dl) {
				t.Fatalf("%s resolves to %v, want only %s", name, got, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	old := newNode("ttest-redeploy", "old")
	waitFor(old.IP4)
	st, err := old.LC.StatusWithoutPeers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := st.Self.ID
	old.Close()
	if !ctl.DeleteNode(id) {
		t.Fatalf("DeleteNode(%s): control doesn't know the node", id)
	}
	if ctl.DeleteNode(tailcfg.StableNodeID("TESTCTRLnope")) {
		t.Fatal("DeleteNode of an unknown node reported true")
	}

	fresh := newNode("ttest-redeploy", "fresh")
	defer fresh.Close()
	if fresh.IP4 == old.IP4 {
		t.Fatalf("the new node reused %s", old.IP4)
	}
	waitFor(fresh.IP4)
	// The hostname follower runs up to ~700 ms after a map request: the
	// name must still resolve to the new node alone after that.
	time.Sleep(time.Second)
	waitFor(fresh.IP4)
}
