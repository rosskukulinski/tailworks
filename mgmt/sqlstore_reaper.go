package mgmt

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// The reaper's store queries (reaper.go, issue #899). One query classifies
// every live object: the reason the reaper would kill it for, or none.
// Live objects are read through the objects_status_created index
// (migration 202612131700_objects_status_created), so the dead ones, which
// accumulate until a purge, cost nothing; a child's parent is looked up by
// primary key inside the query instead of a GetObject per child.

// Reap reasons: the kill reason of an object the reaper kills.
const (
	ReapTTLExpired   = "ttl_expired"   // past its TTL
	ReapParentDead   = "parent_dead"   // a sub-agent whose parent is dead or gone
	ReapPoolUnjoined = "pool_unjoined" // a pool node its host never joined (poolreap.go)
)

// ReapCandidate is a live object the reaper would kill, and why.
type ReapCandidate struct {
	ID     string
	Reason string
}

// liveStatusList is LiveStatuses as a SQL list.
var liveStatusList = "'" + strings.Join(LiveStatuses, "','") + "'"

// reapReasonCase classifies a live object o, in the reaper's precedence: its
// TTL first, then its parent, then the pool deadline. NULL is "not a
// candidate". Its placeholders are reapReasonArgs(now), in order.
var reapReasonCase = "CASE" +
	" WHEN o.ttl_seconds > 0 AND o.created_at + o.ttl_seconds * 1000 <= ? THEN '" + ReapTTLExpired + "'" +
	" WHEN o.parent_id <> '' AND NOT EXISTS (SELECT 1 FROM objects p WHERE p.id = o.parent_id AND p.status IN (" + liveStatusList + ")) THEN '" + ReapParentDead + "'" +
	" WHEN o.namespace = ? AND o.status IN (?, ?) AND o.created_at + ? <= ? THEN '" + ReapPoolUnjoined + "'" +
	" END"

func reapReasonArgs(now time.Time) []any {
	ms := now.UnixMilli()
	return []any{ms, PoolNamespace, StatusPending, StatusMinted, poolJoinDeadline.Milliseconds(), ms}
}

// reapCountsSQL counts the live objects per reap reason.
func reapCountsSQL() string {
	return "SELECT reason, COUNT(*) FROM (SELECT " + reapReasonCase + " AS reason FROM objects o WHERE o.status IN (" + liveStatusList + ")) c" +
		" WHERE reason IS NOT NULL GROUP BY reason"
}

// reapCandidatesSQL lists the oldest live objects of n reasons, all of
// them when limit is 0.
func reapCandidatesSQL(n, limit int) string {
	ph := strings.TrimSuffix(strings.Repeat("?,", n), ",")
	q := "SELECT id, reason FROM (SELECT o.id AS id, o.created_at AS created_at, " + reapReasonCase + " AS reason FROM objects o WHERE o.status IN (" + liveStatusList + ")) c" +
		" WHERE reason IN (" + ph + ") ORDER BY created_at, id"
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	return q
}

// ReapCounts counts, per reap reason, the live objects it applies to at now.
func (s *SQLStore) ReapCounts(ctx context.Context, now time.Time) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, s.q(reapCountsSQL()), reapReasonArgs(now)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var reason string
		var n int64
		if err := rows.Scan(&reason, &n); err != nil {
			return nil, err
		}
		out[reason] = int(n)
	}
	return out, rows.Err()
}

// ReapCandidates lists the live objects the given reasons apply to at now,
// oldest first; at most limit of them when limit > 0.
func (s *SQLStore) ReapCandidates(ctx context.Context, now time.Time, reasons []string, limit int) ([]ReapCandidate, error) {
	if len(reasons) == 0 {
		return nil, nil
	}
	args := reapReasonArgs(now)
	for _, r := range reasons {
		args = append(args, r)
	}
	rows, err := s.db.QueryContext(ctx, s.q(reapCandidatesSQL(len(reasons), limit)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReapCandidate
	for rows.Next() {
		var c ReapCandidate
		if err := rows.Scan(&c.ID, &c.Reason); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
