package mgmt

import (
	"context"

	"testing"
	"time"
)

// Retired journals are purged once past their keep time, once: entries
// gone, the store marked (ADR-060 REC.16a). SQLite always; Postgres with
// TW_TEST_POSTGRES_DSN (make test-pg).
func TestPurgeRetiredJournals(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		seal := func(_ int64, d []byte) ([]byte, error) { return d, nil }
		for _, name := range []string{"old", "new", "live"} {
			if _, err := s.CreateStore(ctx, StoreInfo{TenantID: "tn", Workload: "w", Kind: "kv", Name: name, Incarnation: "si_" + name, CreatedAt: 1, UpdatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AppendStore(ctx, "tn", "w", "kv", name, "si_"+name, 0, []storeEntryIn{{Data: []byte("a")}, {Data: []byte("b")}}, seal, 1<<20, 0, 2); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := s.RetireStore(ctx, "tn", "w", "kv", "old", "si_old", 2, "h1", 1000, ""); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.RetireStore(ctx, "tn", "w", "kv", "new", "si_new", 2, "h1", 5000, ""); err != nil {
			t.Fatal(err)
		}
		got, err := s.PurgeRetiredJournals(ctx, 2000, 9000)
		if err != nil || len(got) != 1 || got[0].Name != "old" {
			t.Fatalf("purge: %+v %v, want only old", got, err)
		}
		for name, wantRows := range map[string]int{"old": 0, "new": 2, "live": 2} {
			rows, _, err := s.ReadStore(ctx, "si_"+name, 0, 10, 1<<20)
			if err != nil || len(rows) != wantRows {
				t.Errorf("%s: %d entries left (%v), want %d", name, len(rows), err, wantRows)
			}
		}
		st, _ := s.GetStore(ctx, "tn", "w", "kv", "old")
		if st.Retired == nil || st.Retired.JournalPurgedAt != 9000 || st.Entries != 0 || st.Head != 2 {
			t.Fatalf("old after purge: %+v retired %+v", st, st.Retired)
		}
		if again, _ := s.PurgeRetiredJournals(ctx, 2000, 9500); len(again) != 0 {
			t.Fatalf("purged twice: %+v", again)
		}
	})
}

// A host reads a retired journal only when it asks to (retired=true, for
// recover); admins can't; recover refuses journaled stores, R2 indexes and
// purged journals (ADR-060 I.13a).
func TestRecoverStoreRefusals(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	h1, c := s.e.asHost("h1"), s.e.c
	ctx := context.Background()

	var r StoreAppendResult
	h1.ok("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("a", storeValue)}}, &r)
	// Journaled: nothing to recover.
	c.fail("POST", s.storePath("kv", "sessions", "recover", 0), map[string]any{}, 400, "bad_request")

	h1.ok("POST", s.storePath("kv", "sessions", "retire", s.epoch), map[string]any{"after": r.Head, "incarnation": r.Incarnation}, nil)
	var p StoreJournalPage
	h1.ok("GET", s.journal(s.epoch, "retired=true"), nil, &p)
	if len(p.Entries) != 1 || entryValue(t, p.Entries[0].Data) != storeValue {
		t.Fatalf("retired read by the host: %v", p)
	}
	h1.fail("GET", s.journal(s.epoch, ""), nil, 409, "store_replicated")
	c.fail("GET", s.journal(0, "retired=true"), nil, 400, "bad_request")

	// R2 indexes can't be recovered.
	var r2 StoreAppendResult
	h1.ok("POST", s.storePath("r2", "files", "journal", s.epoch), map[string]any{"after": 0, "entries": []any{entry("", "x")}}, &r2)
	h1.ok("POST", s.storePath("r2", "files", "retire", s.epoch), map[string]any{"after": r2.Head, "incarnation": r2.Incarnation}, nil)
	c.fail("POST", s.storePath("r2", "files", "recover", 0), map[string]any{}, 400, "bad_request")

	// Past its keep time the journal is purged: recover and the retired
	// read answer store_journal_gone.
	if _, err := s.e.store.PurgeRetiredJournals(ctx, time.Now().Add(time.Minute).UnixMilli(), time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	c.fail("POST", s.storePath("kv", "sessions", "recover", 0), map[string]any{}, 409, "store_journal_gone")
	h1.fail("GET", s.journal(s.epoch, "retired=true"), nil, 409, "store_journal_gone")
	var st StoreInfo
	c.ok("GET", s.storePath("kv", "sessions", "", 0), nil, &st)
	if st.Retired == nil || st.Retired.JournalPurgedAt == 0 {
		t.Fatalf("purged store: retired %+v", st.Retired)
	}

}
