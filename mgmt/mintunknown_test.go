package mgmt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// unknownStore is the store under a mint whose commit outcome can't be read
// back (#1053): it fails the first mint commit of an object in namespace ns,
// after letting it land or not, and then the object's reads, once or until
// the test calls recover, as a Postgres timing out under lock contention
// does. It embeds *SQLStore, so it keeps every optional store capability
// (store_caps.go).
type unknownStore struct {
	*SQLStore
	ns      string // the namespace whose first mint commit is failed
	land    bool   // the failed commit lands anyway (only its acknowledgement is lost)
	oneRead bool   // fail one read of the object, not all of them

	mu     sync.Mutex
	object string // the object whose commit was failed ("" until then)
	keyID  string // the key that commit carried
	fail   bool   // the object's reads fail
	failed int    // reads failed so far
}

func (s *unknownStore) UpdateObject(ctx context.Context, id string, fence *Fence, fn func(*Object) error) (Object, error) {
	s.mu.Lock()
	done := s.object != ""
	s.mu.Unlock()
	if done || fence != nil {
		return s.SQLStore.UpdateObject(ctx, id, fence, fn)
	}
	// The mint commit is the unfenced update that takes a pending object to
	// minted; fn on a copy tells.
	cur, err := s.SQLStore.GetObject(ctx, id)
	if err != nil || cur.Status != StatusPending || cur.Namespace != s.ns {
		return s.SQLStore.UpdateObject(ctx, id, fence, fn)
	}
	probe := cur
	if fn(&probe) != nil || probe.Status != StatusMinted || probe.KeyID == "" {
		return s.SQLStore.UpdateObject(ctx, id, fence, fn)
	}
	s.mu.Lock()
	s.object, s.keyID, s.fail = id, probe.KeyID, true
	s.mu.Unlock()
	if s.land {
		if _, err := s.SQLStore.UpdateObject(ctx, id, fence, fn); err != nil {
			return Object{}, err
		}
	}
	return Object{}, fmt.Errorf("commit: %w", context.DeadlineExceeded)
}

func (s *unknownStore) GetObject(ctx context.Context, id string) (Object, error) {
	s.mu.Lock()
	fail := s.fail && id == s.object
	if fail {
		s.failed++
		if s.oneRead {
			s.fail = false
		}
	}
	s.mu.Unlock()
	if fail {
		return Object{}, fmt.Errorf("get object: %w", context.DeadlineExceeded)
	}
	return s.SQLStore.GetObject(ctx, id)
}

// recover lets the object's reads answer again.
func (s *unknownStore) recover() {
	s.mu.Lock()
	s.fail = false
	s.mu.Unlock()
}

// attempt is the failed commit's object and key, and how many reads of the
// object failed.
func (s *unknownStore) attempt() (object, keyID string, failed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.object, s.keyID, s.failed
}

// newUnknownEnv is a testEnv on an unknownStore for namespace A, with a
// tenant, a host h1 and a deployment declaring class A.
func newUnknownEnv(t *testing.T, land, oneRead bool) (e *testEnv, us *unknownStore, h1 *apiClient, tenantID string) {
	e = newTestEnvWith(t, func(cfg *Config) {
		us = &unknownStore{SQLStore: cfg.Store.(*SQLStore), ns: "A", land: land, oneRead: oneRead}
		cfg.Store = us
	})
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}}, nil)
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "w", "bundle": noConfigBundle(t), "namespaces": []ClassConfig{
		{Class: "A", Tags: []string{"tag:tw-agent-support"}}}}, nil)
	return e, us, h1, tn.TenantID
}

// waitLog waits for substr in mgmt's log.
func (e *testEnv) waitLog(t *testing.T, substr string, within time.Duration) {
	t.Helper()
	for dl := time.Now().Add(within); !strings.Contains(e.logs.String(), substr); {
		if time.Now().After(dl) {
			l := e.logs.String()
			t.Fatalf("no %q in the log within %v; tail:\n%s", substr, within, l[max(0, len(l)-3000):])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitMinted polls the store (directly, not through the test's wrapper)
// until the object is minted, sweeping pending objects every second in case
// the mint worker's retry read the object while its reads failed and
// dropped it (the reaper's sweep would, in an hour).
func (e *testEnv) waitMinted(t *testing.T, id string, within time.Duration) Object {
	t.Helper()
	dl, sweep := time.Now().Add(within), time.Now().Add(time.Second)
	for {
		o, err := e.store.GetObject(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if o.Status == StatusMinted {
			return o
		}
		if time.Now().After(dl) {
			l := e.logs.String()
			t.Fatalf("object %s is %s (key %q) after %v; log tail:\n%s", id, o.Status, o.KeyID, within, l[max(0, len(l)-3000):])
		}
		if time.Now().After(sweep) {
			e.m.sweepPending(context.Background())
			sweep = time.Now().Add(time.Second)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// releasable releases the object's credential to h and checks it is
// keyID's secret: the object holds the key, its custody entry is there and
// the key is live at the API.
func (e *testEnv) releasable(t *testing.T, h *apiClient, id, keyID string) {
	t.Helper()
	o, err := e.store.GetObject(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != StatusMinted || o.KeyID != keyID {
		t.Fatalf("object %s is %s with key %q, want minted with %s", id, o.Status, o.KeyID, keyID)
	}
	if _, err := e.m.custody.Get(context.Background(), custodyName(o)); err != nil {
		t.Fatalf("custody entry %s: %v", custodyName(o), err)
	}
	if e.ts.wasDeleted(keyID) {
		t.Fatalf("key %s was deleted at the API", keyID)
	}
	var cred Credential
	h.ok("POST", "/v1/objects/"+id+"/credentials?epoch=1", nil, &cred)
	e.ts.mu.Lock()
	secret := e.ts.secrets[keyID]
	e.ts.mu.Unlock()
	if cred.AuthKey != secret {
		t.Fatalf("the released credential is not key %s's secret", keyID)
	}
}

// The landed check retries its read: a mint commit that landed but whose
// acknowledgement was lost, followed by one failed read of the object, is
// a mint like any other (nothing undone, no reconcile).
func TestMintLandedReadRetried(t *testing.T) {
	t.Parallel()
	e, us, h1, tenant := newUnknownEnv(t, true, true)
	var a CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tenant, "namespace": "A", "objectName": "a"}, &a)
	o := e.waitMinted(t, a.ObjectID, 30*time.Second)
	_, keyID, failed := us.attempt()
	if o.KeyID != keyID || failed != 1 {
		t.Fatalf("object key %q, want the landed commit's %q; %d reads failed, want 1", o.KeyID, keyID, failed)
	}
	if strings.Contains(e.logs.String(), "mint outcome unknown") {
		t.Fatal("one failed read made the outcome unknown: the read was not retried")
	}
	e.releasable(t, h1, a.ObjectID, keyID)
}

// A mint commit that landed but whose acknowledgement was lost, under a
// store that then fails every read of the object within the mint's budget:
// the outcome is unknown, nothing is undone, and once the store answers the
// reconcile keeps the attempt. Before #1053 the attempt was undone at once,
// leaving the object minted with no custody entry (I3 in e2e/multimgmt
// TestMM_S10_KillStorm under load: custody: not found).
func TestMintUnknownOutcomeKept(t *testing.T) {
	t.Parallel()
	e, us, h1, tenant := newUnknownEnv(t, true, false)
	var a CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tenant, "namespace": "A", "objectName": "a"}, &a)
	e.waitLog(t, `msg="mint outcome unknown; reconciling" object=`+a.ObjectID, mintFinishTimeout+30*time.Second)
	_, keyID, failed := us.attempt()
	// Unknown is not "did not land": the key and its custody entry stay.
	o, err := e.store.GetObject(context.Background(), a.ObjectID)
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != StatusMinted || o.KeyID != keyID {
		t.Fatalf("object is %s with key %q; the failed commit (key %s) should have landed", o.Status, o.KeyID, keyID)
	}
	if e.ts.wasDeleted(keyID) {
		t.Fatalf("key %s was deleted while the outcome was unknown", keyID)
	}
	if _, err := e.m.custody.Get(context.Background(), custodyName(o)); err != nil {
		t.Fatalf("custody entry %s gone while the outcome was unknown: %v", custodyName(o), err)
	}
	us.recover()
	e.waitLog(t, `msg="mint outcome reconciled" object=`+a.ObjectID+" keyID="+keyID+" outcome=kept", 30*time.Second)
	e.releasable(t, h1, a.ObjectID, keyID)
	t.Logf("%d reads of %s failed before the store answered; key %s kept", failed, a.ObjectID, keyID)
}

// A mint commit that did not land, under a store that then fails every read
// of the object within the mint's budget: the outcome is unknown, the key
// stays live until the store answers, then the reconcile undoes the attempt
// (the key is deleted at the API, its custody entry goes) and the retry
// mints the object with another key.
func TestMintUnknownOutcomeUndone(t *testing.T) {
	t.Parallel()
	e, us, h1, tenant := newUnknownEnv(t, false, false)
	var a CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tenant, "namespace": "A", "objectName": "a"}, &a)
	e.waitLog(t, `msg="mint outcome unknown; reconciling" object=`+a.ObjectID, mintFinishTimeout+30*time.Second)
	_, k1, _ := us.attempt()
	stale := custodyKeyName(Object{TenantID: tenant, ID: a.ObjectID}, k1)
	if e.ts.wasDeleted(k1) {
		t.Fatalf("key %s was deleted while the outcome was unknown", k1)
	}
	if _, err := e.m.custody.Get(context.Background(), stale); err != nil {
		t.Fatalf("custody entry %s gone while the outcome was unknown: %v", stale, err)
	}
	us.recover()
	e.waitLog(t, `msg="mint outcome reconciled" object=`+a.ObjectID+" keyID="+k1+" outcome=undone", 30*time.Second)
	if !e.ts.wasDeleted(k1) {
		t.Fatalf("key %s of the commit that did not land was left live (I3)", k1)
	}
	if _, err := e.m.custody.Get(context.Background(), stale); !errors.Is(err, ErrNotFound) {
		t.Fatalf("custody entry %s of the commit that did not land: err %v, want not found", stale, err)
	}
	o := e.waitMinted(t, a.ObjectID, 30*time.Second)
	if o.KeyID == k1 {
		t.Fatalf("object holds key %s, whose commit did not land", k1)
	}
	e.releasable(t, h1, a.ObjectID, o.KeyID)
	t.Logf("key %s undone; object minted with %s", k1, o.KeyID)
}

// newUnknownPoolEnv is a poolEnv whose store fails the first pooled-key
// adoption commit of class SupportAgent, as newUnknownEnv.
func newUnknownPoolEnv(t *testing.T, land bool) (*poolEnv, *unknownStore) {
	var us *unknownStore
	e := newPoolEnv(t, 0, func(cfg *Config) {
		us = &unknownStore{SQLStore: cfg.Store.(*SQLStore), ns: "SupportAgent", land: land}
		cfg.Store = us
	})
	e.waitWarm(t, PoolName([]string{"tag:tw-agent-support"}, false), 1, 10*time.Second)
	return e, us
}

// adoptWarmKey's commit has the same three outcomes. Landed with the
// acknowledgement lost and the object unreadable: the pooled key stays the
// object's, and the reconcile finishes the adoption (the pool's copies go).
func TestWarmAdoptUnknownOutcomeKept(t *testing.T) {
	t.Parallel()
	e, us := newUnknownPoolEnv(t, true)
	var a CreateObjectResponse
	e.h1.ok("POST", "/v1/objects", map[string]any{"tenantID": e.tenant, "namespace": "SupportAgent", "objectName": "alice"}, &a)
	e.waitLog(t, `msg="mint outcome unknown; reconciling" object=`+a.ObjectID, mintFinishTimeout+30*time.Second)
	_, keyID, _ := us.attempt()
	if !strings.HasPrefix(e.ts.keyDesc(keyID), "tw pool ") {
		t.Fatalf("the failed commit's key %s was not a pooled key (description %q)", keyID, e.ts.keyDesc(keyID))
	}
	if e.ts.wasDeleted(keyID) {
		t.Fatalf("pooled key %s was revoked while the outcome was unknown", keyID)
	}
	us.recover()
	e.waitLog(t, `msg="mint outcome reconciled" object=`+a.ObjectID+" keyID="+keyID+" outcome=kept", 30*time.Second)
	e.releasable(t, e.h1, a.ObjectID, keyID)
	if _, err := e.m.custody.Get(context.Background(), poolCustodyName(e.tenant, keyID)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the pool's custody copy of the adopted key: err %v, want not found", err)
	}
	for _, k := range mustWarmKeys(t, e.testEnv, WarmKeyTaken) {
		if k.KeyID == keyID {
			t.Fatalf("warm key row %s still taken after the adoption was kept", keyID)
		}
	}
}

// Not landed and the object unreadable: the pooled key stays live until the
// store answers, then the reconcile revokes it (with its pool row and both
// custody entries) and the retry mints the object with another key.
func TestWarmAdoptUnknownOutcomeUndone(t *testing.T) {
	t.Parallel()
	e, us := newUnknownPoolEnv(t, false)
	var a CreateObjectResponse
	e.h1.ok("POST", "/v1/objects", map[string]any{"tenantID": e.tenant, "namespace": "SupportAgent", "objectName": "alice"}, &a)
	e.waitLog(t, `msg="mint outcome unknown; reconciling" object=`+a.ObjectID, mintFinishTimeout+30*time.Second)
	_, k1, _ := us.attempt()
	stale := custodyKeyName(Object{TenantID: e.tenant, ID: a.ObjectID}, k1)
	if e.ts.wasDeleted(k1) {
		t.Fatalf("pooled key %s was revoked while the outcome was unknown", k1)
	}
	us.recover()
	e.waitLog(t, `msg="mint outcome reconciled" object=`+a.ObjectID+" keyID="+k1+" outcome=undone", 30*time.Second)
	if !e.ts.wasDeleted(k1) {
		t.Fatalf("pooled key %s of the commit that did not land was left live (I3)", k1)
	}
	for _, name := range []string{stale, poolCustodyName(e.tenant, k1)} {
		if _, err := e.m.custody.Get(context.Background(), name); !errors.Is(err, ErrNotFound) {
			t.Fatalf("custody entry %s: err %v, want not found", name, err)
		}
	}
	for _, k := range mustWarmKeys(t, e.testEnv, WarmKeyTaken) {
		if k.KeyID == k1 {
			t.Fatalf("warm key row %s still there after the adoption was undone", k1)
		}
	}
	o := e.waitMinted(t, a.ObjectID, 30*time.Second)
	if o.KeyID == k1 {
		t.Fatalf("object holds key %s, whose commit did not land", k1)
	}
	e.releasable(t, e.h1, a.ObjectID, o.KeyID)
	t.Logf("pooled key %s undone; object minted with %s", k1, o.KeyID)
}

// mustWarmKeys lists the warm keys in status.
func mustWarmKeys(t *testing.T, e *testEnv, status string) []WarmKey {
	t.Helper()
	ks, err := e.store.ListWarmKeys(context.Background(), status)
	if err != nil {
		t.Fatal(err)
	}
	return ks
}
