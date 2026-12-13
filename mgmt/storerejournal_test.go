package mgmt

import (
	"testing"
)

// TestStoreRejournal (ADR-060 I.13): the lease holder rebuilds a retired
// store's journal in phases; the commit makes it the store's journal under
// a new incarnation, un-retires the store and pins it, so it can't hand
// over again until an admin releases it. A begin drops an unfinished
// rebuild; a stale incarnation is refused.
func TestStoreRejournal(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	h1, c := s.e.asHost("h1"), s.e.c
	host := s.storePath("kv", "sessions", "rejournal-host", s.epoch)

	var r StoreAppendResult
	h1.ok("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("old", "old")}}, &r)
	// Journaled: nothing to rebuild.
	h1.fail("POST", host, map[string]any{"phase": "begin"}, 400, "bad_request")
	c.fail("POST", s.storePath("kv", "sessions", "rejournal", 0), map[string]any{}, 400, "bad_request")
	h1.ok("POST", s.storePath("kv", "sessions", "retire", s.epoch), map[string]any{"after": r.Head, "incarnation": r.Incarnation}, nil)

	// An unfinished rebuild is dropped by the next begin.
	var b1, b2 StoreRejournalResult
	h1.ok("POST", host, map[string]any{"phase": "begin"}, &b1)
	h1.ok("POST", host, map[string]any{"phase": "append", "incarnation": b1.Incarnation, "entries": []any{entry("x", "stale")}}, nil)
	h1.ok("POST", host, map[string]any{"phase": "begin"}, &b2)
	if b2.Incarnation == b1.Incarnation || b2.Incarnation == r.Incarnation {
		t.Fatalf("begin: incarnations %s, %s, store %s", b1.Incarnation, b2.Incarnation, r.Incarnation)
	}
	h1.fail("POST", host, map[string]any{"phase": "append", "incarnation": b1.Incarnation, "entries": []any{entry("x", "stale")}}, 409, "store_conflict")
	h1.fail("POST", host, map[string]any{"phase": "commit", "incarnation": b1.Incarnation}, 409, "store_conflict")
	h1.fail("POST", s.storePath("kv", "sessions", "rejournal-host", s.epoch+1), map[string]any{"phase": "begin"}, 409, "lease_lost")

	var a StoreRejournalResult
	h1.ok("POST", host, map[string]any{"phase": "append", "incarnation": b2.Incarnation, "entries": []any{entry("a", "A"), entry("b", "B")}}, &a)
	h1.ok("POST", host, map[string]any{"phase": "append", "incarnation": b2.Incarnation, "entries": []any{entry("c", "C")}}, &a)
	if a.Head != 3 {
		t.Fatalf("appends: head %d, want 3", a.Head)
	}
	var cm StoreRejournalResult
	h1.ok("POST", host, map[string]any{"phase": "commit", "incarnation": b2.Incarnation}, &cm)
	if cm.Incarnation != b2.Incarnation || cm.Head != 3 {
		t.Fatalf("commit: %+v", cm)
	}

	// The store is journaled again, under the new incarnation, pinned.
	var st StoreInfo
	c.ok("GET", s.storePath("kv", "sessions", "", 0), nil, &st)
	if st.Retired != nil || st.JournalPinnedAt == 0 || st.Incarnation != b2.Incarnation || st.Head != 3 || st.Entries != 3 {
		t.Fatalf("after commit: %+v (retired %+v)", st, st.Retired)
	}
	var p StoreJournalPage
	h1.ok("GET", s.journal(s.epoch, ""), nil, &p)
	got := ""
	for _, e := range p.Entries {
		got += entryValue(t, e.Data)
	}
	if got != "ABC" {
		t.Fatalf("rebuilt journal: %q, want ABC (the old and the stale entries gone)", got)
	}
	h1.ok("POST", s.journal(s.epoch, ""), map[string]any{"after": 3, "incarnation": b2.Incarnation, "entries": []any{entry("d", "D")}}, &r)

	// Pinned: it can't hand over again until released.
	h1.fail("POST", s.storePath("kv", "sessions", "retire", s.epoch), map[string]any{"after": r.Head, "incarnation": r.Incarnation}, 409, "store_not_replicable")
	var rel StoreInfo
	c.ok("POST", s.storePath("kv", "sessions", "rejournal", 0), map[string]any{"release": true}, &rel)
	if rel.JournalPinnedAt != 0 {
		t.Fatalf("release: still pinned %+v", rel)
	}
	h1.ok("POST", s.storePath("kv", "sessions", "retire", s.epoch), map[string]any{"after": r.Head, "incarnation": r.Incarnation}, nil)

	// R2 and D1 rebuild too; other kinds have no replicated copy.
	c.fail("POST", s.storePath("zz", "things", "rejournal", 0), map[string]any{}, 404, "unknown_store")
}
