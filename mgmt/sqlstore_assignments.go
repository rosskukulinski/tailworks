package mgmt

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"strings"
	"time"
)

// A host's assignments in one statement each (issue #898, audit finding
// A-03). Assignments used to read the host's latest deployments and then
// one lease per deployment, and a heartbeat renewed one lease and wrote
// one status (and one active_at probe) per deployment, so the statements
// per heartbeat grew with the host's deployments. Now a heartbeat is a
// fixed number of statements whatever the host runs, and a listing is
// one join. BenchmarkHeartbeat (heartbeat_bench_test.go) measures it.

// assignmentsJoin and assignmentsWhere select the latest deployment (d)
// of every (tenant, workload) placed on host ? whose lease (l) the host
// holds: what Assignments returns, in one query.
const (
	assignmentsJoin = ` FROM deployments d
	JOIN leases l ON l.name = d.tenant_id || '/' || d.workload AND l.holder = d.host_id`
	assignmentsWhere = ` WHERE d.host_id = ? AND NOT EXISTS (SELECT 1 FROM deployments n WHERE n.tenant_id = d.tenant_id AND n.workload = d.workload
	  AND (n.created_at > d.created_at OR (n.created_at = d.created_at AND n.id > d.id)))`
)

// Assignments returns the latest deployment of every (tenant, workload)
// whose namespace lease this host currently holds, with the lease's
// epoch and since and the workload's last cron minute, oldest first. A
// listing (v1.go ListHostAssignments) is this query, after the host
// lookups, plus one tenant read per tenant and one per public workload.
//
// limits.md#assignments-listing
func (s *SQLStore) Assignments(ctx context.Context, hostID string) ([]Deployment, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+prefixCols("d.", deployCols)+`, l.epoch, l.since_epoch, COALESCE(c.minute, 0)`+
		assignmentsJoin+`
	LEFT JOIN workload_cron_last c ON c.tenant_id = d.tenant_id AND c.workload = d.workload`+
		assignmentsWhere+` ORDER BY d.created_at, d.id`), hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deployment
	for rows.Next() {
		var epoch, since, cron int64
		d, err := scanDeployment(extraScanner{rows, []any{&epoch, &since, &cron}})
		if err != nil {
			return nil, err
		}
		d.Epoch, d.LeaseSince, d.CronLast = epoch, since, cron
		out = append(out, d)
	}
	return out, rows.Err()
}

// extraScanner scans a row's columns into dst followed by extra, so a
// scanner of a fixed column list (scanDeployment) can read a row that
// joins more columns after them.
type extraScanner struct {
	rows  *sql.Rows
	extra []any
}

func (e extraScanner) Scan(dst ...any) error { return e.rows.Scan(append(dst, e.extra...)...) }

// AssignmentsVersion identifies the host's assignments as Assignments
// returns them: it changes when a deployment joins or leaves them or a
// lease changes epoch or since, and only then. The heartbeat answers it
// so a host whose assignments are unchanged doesn't list them
// (hostd/assignsync.go). Opaque to callers; compare for equality.
func (s *SQLStore) AssignmentsVersion(ctx context.Context, hostID string) (string, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT d.id, l.epoch, l.since_epoch`+assignmentsJoin+assignmentsWhere+` ORDER BY d.created_at, d.id`), hostID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := fnv.New64a()
	n := 0
	for rows.Next() {
		var id string
		var epoch, since int64
		if err := rows.Scan(&id, &epoch, &since); err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s:%d:%d;", id, epoch, since)
		n++
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d-%016x", n, h.Sum64()), nil
}

// HostByNodeID is the registered host whose tailnet node is nodeID
// (ErrNotFound: none). With several (a node registered again under a new
// host ID), the newest registration wins, as TailnetHandler's scan of
// every host did before it used this.
func (s *SQLStore) HostByNodeID(ctx context.Context, nodeID string) (Host, error) {
	return scanHost(s.db.QueryRowContext(ctx, s.q("SELECT "+hostCols+" FROM hosts WHERE node_id = ? ORDER BY created_at DESC, id DESC LIMIT 1"), nodeID))
}

// LeaseRenewal is one lease a heartbeat renews: (name, epoch) as the
// host believes it holds it.
type LeaseRenewal struct {
	Name  string
	Epoch int64
}

// batchRows bounds the rows one batched statement carries (3 parameters
// each here), well inside SQLite's and Postgres's parameter limits.
const batchRows = 500

// RenewLeases is RenewLease for every lease in ls, in one statement per
// batchRows: each is renewed iff holder still holds it at that epoch. It
// returns the renewed leases; one that is missing is lost (RenewLease's
// ErrLeaseLost). A repeated (name, epoch) is renewed, and returned, once.
func (s *SQLStore) RenewLeases(ctx context.Context, holder string, ls []LeaseRenewal, ttl time.Duration, now time.Time) ([]Lease, error) {
	var out []Lease
	for len(ls) > 0 {
		chunk := ls
		if len(chunk) > batchRows {
			chunk = ls[:batchRows]
		}
		ls = ls[len(chunk):]
		conds := make([]string, 0, len(chunk))
		args := []any{now.Add(ttl).UnixMilli(), holder}
		for _, l := range chunk {
			conds = append(conds, "(name = ? AND epoch = ?)")
			args = append(args, l.Name, l.Epoch)
		}
		rows, err := s.db.QueryContext(ctx, s.q(`UPDATE leases SET expires_at = ? WHERE holder = ? AND holder <> '' AND (`+strings.Join(conds, " OR ")+`)
		RETURNING name, holder, epoch, expires_at, since_epoch`), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var l Lease
			if err := rows.Scan(&l.Name, &l.Holder, &l.Epoch, &l.ExpiresAt, &l.Since); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetDeploymentStatuses is SetDeploymentStatus for every status in sts,
// and MarkDeploymentActive(now) for the ones reported active, in one
// statement per batchRows: a heartbeat that reports what the store
// already says writes nothing, whatever the host runs. Statuses of
// deployments not on hostID are ignored, as SetDeploymentStatus ignores
// them.
func (s *SQLStore) SetDeploymentStatuses(ctx context.Context, hostID string, sts []DeploymentStatus, now int64) error {
	for len(sts) > 0 {
		chunk := sts
		if len(chunk) > batchRows {
			chunk = sts[:batchRows]
		}
		sts = sts[len(chunk):]
		vals := make([]string, 0, len(chunk))
		args := []any{now}
		for _, st := range chunk {
			vals = append(vals, "(?, ?, ?)")
			args = append(args, st.DeploymentID, st.Status, st.Error)
		}
		args = append(args, hostID)
		// The VALUES rows are (id, status, error): column1..3 in both
		// dialects. UPDATE … FROM needs SQLite 3.33 (modernc ships newer).
		if _, err := s.db.ExecContext(ctx, s.q(`UPDATE deployments SET host_status = v.column2, host_error = v.column3,
		  active_at = CASE WHEN v.column2 = 'active' AND deployments.active_at = 0 THEN ? ELSE deployments.active_at END
		FROM (VALUES `+strings.Join(vals, ", ")+`) AS v
		WHERE deployments.id = v.column1 AND deployments.host_id = ?
		  AND (deployments.host_status <> v.column2 OR deployments.host_error <> v.column3 OR (v.column2 = 'active' AND deployments.active_at = 0))`), args...); err != nil {
			return err
		}
	}
	return nil
}
