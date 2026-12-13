package mgmt

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestStoreReapReasons: the SQL classification of live objects
// (sqlstore_reaper.go) decides what the reaper kills and why, in the
// reaper's precedence (the TTL, then the parent, then the pool deadline),
// on both dialects: the counts per reason, the candidates oldest first,
// and nothing for a dead object, a fresh TTL, a live parent, a joined pool
// node or a plain object past the pool deadline.
func TestStoreReapReasons(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		const created = int64(1_000_000)
		ttl := poolJoinDeadline.Milliseconds() / 1000
		now := time.UnixMilli(created + poolJoinDeadline.Milliseconds()) // the pool deadline of an object created at created; a TTL of ttl s ends at the same instant
		put := func(id, ns, status string, ttlSec int64, parent string, at int64) {
			t.Helper()
			if err := s.CreateObject(ctx, Object{ID: id, TenantID: "tn_reap", Workload: "w", Namespace: ns, Name: id, Hostname: id, RootID: id,
				ParentID: parent, Status: status, TTLSeconds: ttlSec, CreatedAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		put("livep", "A", StatusReady, 0, "", created-10)
		put("deadp", "A", StatusKilled, 0, "", created-10)
		put("ttl", "A", StatusReady, ttl, "", created)        // expires exactly now: reaped
		put("ttlfresh", "A", StatusReady, ttl+1, "", created) // one second to go
		put("nottl", "A", StatusReady, 0, "", created)
		put("orphan", "A", StatusMinted, 0, "gone", created+1) // no such parent row
		put("childdead", "A", StatusReady, 0, "deadp", created+2)
		put("childlive", "A", StatusReady, 0, "livep", created+2)
		put("both", "A", StatusReady, ttl, "deadp", created) // expired and orphaned: the TTL comes first
		put("poolminted", PoolNamespace, StatusMinted, 0, "", created-3)
		put("poolpending", PoolNamespace, StatusPending, 0, "", created)
		put("poolfresh", PoolNamespace, StatusMinted, 0, "", created+1) // one ms short of the deadline
		put("pooljoined", PoolNamespace, StatusReady, 0, "", created-5)
		put("plainold", "SupportAgent", StatusMinted, 0, "", created-5) // not a pool node: waits for its host
		put("deadttl", "A", StatusKilled, 1, "", created)               // dead already
		put("deadorphan", "A", StatusFailed, 0, "gone", created)

		counts, err := s.ReapCounts(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]int{ReapTTLExpired: 2, ReapParentDead: 2, ReapPoolUnjoined: 2}; !maps.Equal(counts, want) {
			t.Fatalf("counts %v, want %v", counts, want)
		}
		all := []string{ReapTTLExpired, ReapParentDead, ReapPoolUnjoined}
		cands, err := s.ReapCandidates(ctx, now, all, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range cands {
			got = append(got, c.ID+"="+c.Reason)
		}
		want := []string{"poolminted=pool_unjoined", "both=ttl_expired", "poolpending=pool_unjoined", "ttl=ttl_expired", "orphan=parent_dead", "childdead=parent_dead"}
		if !slices.Equal(got, want) {
			t.Fatalf("candidates (oldest first):\n got %v\nwant %v", got, want)
		}
		// One reason, a limit.
		if cands, err = s.ReapCandidates(ctx, now, []string{ReapParentDead}, 1); err != nil || len(cands) != 1 || cands[0].ID != "orphan" {
			t.Fatalf("parent_dead, limit 1: %v %v", cands, err)
		}
		if cands, err = s.ReapCandidates(ctx, now, nil, 0); err != nil || len(cands) != 0 {
			t.Fatalf("no reasons: %v %v", cands, err)
		}
		// A millisecond earlier nothing has expired and the deadline of the
		// pool node created at created hasn't passed (the older one's has);
		// "both" is then just a sub-agent of a dead parent.
		if counts, err = s.ReapCounts(ctx, now.Add(-time.Millisecond)); err != nil || !maps.Equal(counts, map[string]int{ReapParentDead: 3, ReapPoolUnjoined: 1}) {
			t.Fatalf("one ms earlier: counts %v, %v", counts, err)
		}
	})
}

// TestStoreReapQueriesUseStatusIndex: the reaper's queries read live
// objects through objects_status_created (migration
// 202612131700_objects_status_created), not a scan of every object (the
// dead ones accumulate until a purge): the plan names the index on both
// dialects. Postgres is told to avoid sequential scans first, since on a
// test-sized table it would otherwise prefer one; the point is that the
// index serves the queries' shape, as it does once dead objects outnumber
// live ones.
func TestStoreReapQueriesUseStatusIndex(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		for i := range 40 {
			st := StatusKilled
			if i%8 == 0 {
				st = StatusReady
			}
			id := fmt.Sprintf("ix%02d", i)
			if err := s.CreateObject(ctx, Object{ID: id, TenantID: "tn_ix", Workload: "w", Namespace: "A", Name: id, Hostname: id, RootID: id,
				Status: st, TTLSeconds: 1, CreatedAt: int64(i)}); err != nil {
				t.Fatal(err)
			}
		}
		args := reapReasonArgs(time.Now())
		plan := explainPlan(t, s, reapCountsSQL(), args)
		if !strings.Contains(plan, "objects_status_created") {
			t.Errorf("the counts query doesn't read objects through objects_status_created:\n%s", plan)
		}
		plan = explainPlan(t, s, reapCandidatesSQL(3, 0), append(args, ReapTTLExpired, ReapParentDead, ReapPoolUnjoined))
		if !strings.Contains(plan, "objects_status_created") {
			t.Errorf("the candidates query doesn't read objects through objects_status_created:\n%s", plan)
		}
	})
}

// explainPlan is the store's plan for q (with its arguments) as text.
func explainPlan(t *testing.T, s *SQLStore, q string, args []any) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	if s.d == dialectPostgres {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.QueryContext(ctx, "EXPLAIN "+s.q(q), args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}
	rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	return strings.Join(lines, "\n")
}
