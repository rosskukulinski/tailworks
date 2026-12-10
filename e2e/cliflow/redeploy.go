package cliflow

import (
	"fmt"
	"path/filepath"
	"time"
)

// redeployAfterUndeploy is `tw undeploy agent && tw deploy agent` on the
// same host (issue #364): the second deploy must reach a ready workload
// node. It was refused with `bootstrap_failed: the workload node for agent
// is killed` until `tw down --purge`. Deploying right after the undeploy
// also exercises a new node of the same ID while the old one's kill
// tombstone is still up. The new node IDs are tracked for the leftover check.
//
// A Durable Object must answer again too (issue #577): the undeploy killed
// the agent object (a kill marker in its storage), and its storage stays
// on the host, so after the deploy again the same agent answers 200 with
// the state it had (its call count goes on), not 410 killed. magicDNS is
// the agent workload's node before the undeploy.
func (e *Env) redeployAfterUndeploy(magicDNS string) {
	t, res := e.T, e.Res
	t.Helper()
	client := e.NewNode("redeploy")
	hc := client.HTTPClient(e.tmo(10 * time.Second))
	// The workload node is created again under the same hostname, and the
	// old, killed node can stay in the client's netmap under the same
	// MagicDNS name: a real tailnet drops it when tailworks deletes the
	// device, but testcontrol never deletes nodes (the fake API only
	// records the delete). peerIP returns whichever entry it meets first,
	// which was the dead one in #706. So each round tries every address
	// the name has, and a request that gets no answer is retried until a
	// generous deadline: the dead node never answers, and the new node's
	// first call (a cold Durable Object) can be slow on a loaded runner.
	// An answer other than 200 is final (410 killed was #577).
	callAgent := func(step, magic string) float64 {
		t.Helper()
		peerIP(t, client, magic, e.tmo(60*time.Second))
		dl := time.Now().Add(e.tmo(3 * time.Minute))
		var tried []string
		var last httpRes
		for {
			for _, ip := range PeerIPs(client, magic) {
				r := do(hc, "GET", "http://"+ip+"/?agent=redeploy", nil)
				if r.Err != nil {
					tried, last = append(tried, ip), r
					continue
				}
				n, _ := get(r.Body, "calls").(float64)
				if r.Code != 200 || get(r.Body, "agent") != "redeploy" || n < 1 {
					t.Fatalf("%s: agent object at %s: %s", step, ip, r)
				}
				if len(tried) > 0 {
					t.Logf("%s: agent object answered at %s after %d unanswered requests to %v", step, ip, len(tried), tried)
				}
				return n
			}
			if time.Now().After(dl) {
				t.Fatalf("%s: agent object %s: no answer before the deadline (unanswered: %v): %s", step, magic, tried, last)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	before := callAgent("before undeploy", magicDNS)
	var un struct {
		Result struct {
			Killed []string `json:"killed"`
		} `json:"result"`
	}
	e.MustJSON(&un, "undeploy", "agent", "--reason", "e2e: redeploy after undeploy")
	if len(un.Result.Killed) < 2 {
		t.Fatalf("undeploy agent (want the workload node and the agent object killed): %+v", un)
	}
	var dep struct {
		Status   string `json:"status"`
		Endpoint struct {
			MagicDNS string `json:"magicDNS"`
			Status   string `json:"status"`
		} `json:"endpoint"`
	}
	d := e.MustJSON(&dep, "deploy", filepath.Join(e.WorkDir, "agent"))
	if dep.Status != "active" || dep.Endpoint.Status != "ready" || dep.Endpoint.MagicDNS == "" {
		t.Fatalf("redeploy after undeploy: %+v", dep)
	}
	after := callAgent("after the deploy again", dep.Endpoint.MagicDNS)
	if after != before+1 {
		t.Fatalf("agent object after the deploy again: %v calls, want %v (its storage kept)", after, before+1)
	}
	e.TrackObjectNodes()
	res.pass("redeploy_after_undeploy", fmt.Sprintf("agent %s ready again after undeploy (%d objects killed) in %v; its agent object answers with its storage (%v calls)",
		dep.Endpoint.MagicDNS, len(un.Result.Killed), d.Round(time.Millisecond), after))
}
