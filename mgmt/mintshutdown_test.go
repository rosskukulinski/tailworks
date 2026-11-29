package mgmt

import (
	"context"
	"slices"
	"testing"
	"time"
)

// A replica shutting down (SIGTERM: Mgmt.Close cancels its context) while a
// mint is in flight must not leave the key it created behind: the attempt
// finishes, so the key is either the object's or deleted. Before #657 the
// cancelled context aborted the commit and the cleanup DeleteKey alike, the
// claim was released, and the next replica minted a second live key for the
// object (I3 in e2e/multimgmt TestMM_S1_RollingRestart).
func TestMintFinishesAcrossShutdown(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}}, nil)
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "w", "bundle": noConfigBundle(t), "namespaces": []ClassConfig{
		{Class: "A", Tags: []string{"tag:tw-agent-support"}}}}, nil)

	// The key create is held at the API, after the key exists, until mgmt
	// has begun shutting down.
	created, release := make(chan string, 1), make(chan struct{})
	e.ts.mu.Lock()
	e.ts.afterKeyCreate = func(id string) { created <- id; <-release }
	e.ts.mu.Unlock()
	var a CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn.TenantID, "namespace": "A", "objectName": "a"}, &a)
	var key string
	select {
	case key = <-created:
	case <-time.After(10 * time.Second):
		t.Fatal("no key create")
	}

	closed := make(chan struct{})
	go func() { e.m.Close(); close(closed) }()
	for e.m.ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not return")
	}

	o, err := e.store.GetObject(context.Background(), a.ObjectID)
	if err != nil {
		t.Fatal(err)
	}
	e.ts.mu.Lock()
	deleted := slices.Contains(e.ts.deletedKeys, key)
	e.ts.mu.Unlock()
	t.Logf("after shutdown: object %s key %q; created key %s deleted=%v", o.Status, o.KeyID, key, deleted)
	if o.KeyID != key && !deleted {
		t.Fatalf("key %s was created for %s and left live: the object has key %q (status %s)", key, a.ObjectID, o.KeyID, o.Status)
	}
}
