package mgmt

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// mintStallCustody stalls the first object key Put until the mint attempt's
// context runs out, as a replica stalled (SIGSTOP) or cut off from its store
// does.
type mintStallCustody struct {
	Custody
	mu      sync.Mutex
	stalled string // custody name of the stalled Put
}

func (c *mintStallCustody) Put(ctx context.Context, name string, value []byte) error {
	c.mu.Lock()
	first := c.stalled == "" && strings.Contains(name, "/authkey/")
	if first {
		c.stalled = name
	}
	c.mu.Unlock()
	if first {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.Custody.Put(ctx, name, value)
}

// A mint attempt whose context ran out after CreateKey (a stall spent its
// mintFinishTimeout) must still delete the key it created. Before #776 the
// cleanup DeleteKey ran on that expired context, never reached the API, and
// the retry minted a second live key for the object (I3 in e2e/multimgmt
// TestMM_Soak).
func TestMintUndoAfterStall(t *testing.T) {
	t.Parallel()
	var cust *mintStallCustody
	e := newTestEnvWith(t, func(cfg *Config) {
		cust = &mintStallCustody{Custody: cfg.Custody}
		cfg.Custody = cust
	})
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}}, nil)
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "w", "bundle": noConfigBundle(t), "namespaces": []ClassConfig{
		{Class: "A", Tags: []string{"tag:tw-agent-support"}}}}, nil)
	var a CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn.TenantID, "namespace": "A", "objectName": "a"}, &a)

	// The stalled attempt fails after mintFinishTimeout; the retry mints.
	var o Object
	deadline := time.Now().Add(mintFinishTimeout + 20*time.Second)
	for {
		var err error
		if o, err = e.store.GetObject(context.Background(), a.ObjectID); err != nil {
			t.Fatal(err)
		}
		if o.Status != StatusPending || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if o.Status != StatusMinted {
		t.Fatalf("object %s is %s, want minted after the retry", a.ObjectID, o.Status)
	}
	cust.mu.Lock()
	stalledKey := filepath.Base(cust.stalled)
	cust.mu.Unlock()
	e.ts.mu.Lock()
	deleted := slices.Contains(e.ts.deletedKeys, stalledKey)
	e.ts.mu.Unlock()
	t.Logf("stalled attempt's key %s deleted=%v; object minted with %s", stalledKey, deleted, o.KeyID)
	if o.KeyID == stalledKey {
		t.Fatalf("object holds the stalled attempt's key %s, whose custody Put failed", stalledKey)
	}
	if !deleted {
		t.Fatalf("key %s from the stalled attempt was left live: the object also has key %s (I3)", stalledKey, o.KeyID)
	}
}
