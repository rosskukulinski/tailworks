package mgmt

import (
	"context"
	"testing"
	"time"
)

// TestPoolReapUnjoined (#610): a pool node that its host never joined (the
// host crashed between mgmt's create and saving the object) is killed by
// the reaper once poolJoinDeadline has passed on the store clock, with its
// unused key revoked. A joined pool node and an ordinary object of the
// same age stay live, and nothing is reaped before the deadline.
func TestPoolReapUnjoined(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	clk := &stepClock{now: time.Now()}
	e.store.SetClock(clk)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	bundle := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "dist/index.js": "export default {}"})
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle}, nil)
	ctx := context.Background()

	create := func(ns, name string) string {
		t.Helper()
		var r CreateObjectResponse
		h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn.TenantID, "workload": "support", "namespace": ns, "objectName": name}, &r)
		waitFor(t, ns+"/"+name+" minted", func() bool {
			o, err := e.store.GetObject(ctx, r.ObjectID)
			return err == nil && o.Status == StatusMinted && o.KeyID != ""
		})
		return r.ObjectID
	}
	orphan := create(PoolNamespace, "SupportAgent/orphan1")
	joined := create(PoolNamespace, "SupportAgent/joined1")
	h1.ok("POST", "/v1/objects/"+joined+"/credentials?epoch=1&wait=10", nil, &Credential{})
	h1.ok("PATCH", "/v1/objects/"+joined, map[string]any{"status": "ready", "nodeID": "1", "stableNodeID": "nJOINED",
		"magicDNS": joined + ".t.ts.net", "epoch": 1}, nil)
	plain := create("SupportAgent", "alice") // an ordinary object waiting on its host: not the pool reaper's

	clk.advance(poolJoinDeadline - time.Minute)
	if n, err := e.m.Reap(ctx); err != nil || n != 0 {
		t.Fatalf("before the deadline: reaped %d, %v", n, err)
	}
	clk.advance(2 * time.Minute)
	if n, err := e.m.Reap(ctx); err != nil || n != 1 {
		t.Fatalf("after the deadline: reaped %d (want only the orphan), %v", n, err)
	}
	o, _ := e.store.GetObject(ctx, orphan)
	if o.Status != StatusKilled || o.KillReason != "pool_unjoined" || o.KilledBy != "tw-reaper" {
		t.Fatalf("orphan pool node: status %s reason %q by %q", o.Status, o.KillReason, o.KilledBy)
	}
	if !e.ts.wasDeleted(o.KeyID) {
		t.Fatalf("orphan pool node's key %s was not revoked", o.KeyID)
	}
	for _, id := range []string{joined, plain} {
		if x, _ := e.store.GetObject(ctx, id); !x.Live() {
			t.Fatalf("%s reaped: %s %q", id, x.Status, x.KillReason)
		}
	}
}

// TestPoolReapReason: only pending or minted pool nodes past the deadline.
func TestPoolReapReason(t *testing.T) {
	t.Parallel()
	const created = int64(1_000_000)
	late := created + poolJoinDeadline.Milliseconds()
	for _, tc := range []struct {
		ns, status string
		now        int64
		want       string
	}{
		{PoolNamespace, StatusPending, late, "pool_unjoined"},
		{PoolNamespace, StatusMinted, late, "pool_unjoined"},
		{PoolNamespace, StatusMinted, late - 1, ""},
		{PoolNamespace, StatusReady, late, ""},
		{"SupportAgent", StatusMinted, late, ""},
	} {
		o := Object{Namespace: tc.ns, Status: tc.status, CreatedAt: created}
		if got := poolReapReason(o, tc.now); got != tc.want {
			t.Errorf("%s %s at +%d ms: %q, want %q", tc.ns, tc.status, tc.now-created, got, tc.want)
		}
	}
}
