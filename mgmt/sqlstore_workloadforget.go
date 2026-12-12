package mgmt

import (
	"context"
	"database/sql"
	"errors"
)

// ---- workload forget (issue #840) ----
//
// ForgetWorkload removes a stopped workload's deployment history, its
// dead objects, its stores and the queues only it declared in one
// transaction, and queues a workload_purges row for
// every host that ran it (migrations/202612121200_workload_purges.sql).

// errWorkloadRunning: the workload still has a running deployment, or a
// deploy holds its lease.
var errWorkloadRunning = errors.New("workload running")

// workloadForget is what ForgetWorkload deletes.
type workloadForget struct {
	TenantID string
	Workload string
	// Objects are the dead (killed or failed) objects to delete, with
	// their revocations: the ones whose devices were dealt with first.
	Objects []string
	// PublicTailnet and PublicName name the workload's public-name claim.
	PublicTailnet string
	PublicName    string
	Now           int64

	// Queues are the tenant queues to delete with the workload: the ones
	// only it declared (workloadforgetdata.go).
	Queues []string
}

// workloadForgotten is what ForgetWorkload removed.
type workloadForgotten struct {
	Counts  map[string]int64
	Hosts   []string // every host a deployment ran on: each has a purge queued
	Objects []string // the objects deleted

	// Stores ("kind/name") and Queues are the ones deleted, Data their
	// incarnations (sqlstore_workloadforgetdata.go).
	Stores []string
	Queues []string
	Data   workloadDataIncs
}

// workloadPurge is one pending purge of a forgotten workload on a host.
type workloadPurge struct {
	TenantID string `json:"tenantID"`
	Workload string `json:"workload"`
}

// workloadForgetStore is implemented by SQLStore.
type workloadForgetStore interface {
	// ForgetWorkload deletes the workload's deployments (ErrNotFound if it
	// has none), the listed dead objects and their revocations, and its
	// cron, exposure and public-name rows, its stores and the queues
	// f.Queues with their entries and messages, and queues a workload purge for
	// every host a deployment ran on. errWorkloadRunning if its latest
	// deployment is not stopped, a live object remains, or its lease is held.
	ForgetWorkload(ctx context.Context, f workloadForget) (workloadForgotten, error)
	// WorkloadPurges lists the forgotten workloads hostID has not purged yet.
	WorkloadPurges(ctx context.Context, hostID string) ([]workloadPurge, error)
	// PendingWorkloadPurges lists the hosts that have not purged the workload yet.
	PendingWorkloadPurges(ctx context.Context, tenantID, workload string) ([]string, error)
	// AckWorkloadPurge records that hostID purged the workload (ok: it was pending).
	AckWorkloadPurge(ctx context.Context, hostID, tenantID, workload string) (bool, error)
	// HasDeployments reports whether the workload has any deployment record.
	HasDeployments(ctx context.Context, tenantID, workload string) (bool, error)
}

func (s *SQLStore) ForgetWorkload(ctx context.Context, f workloadForget) (workloadForgotten, error) {
	var out workloadForgotten
	err := s.tx(ctx, func(tx *sql.Tx) error {
		out = workloadForgotten{Counts: map[string]int64{}}
		var stoppedAt int64
		err := tx.QueryRowContext(ctx, s.q(`SELECT stopped_at FROM deployments WHERE tenant_id=? AND workload=?
			ORDER BY created_at DESC, id DESC LIMIT 1`), f.TenantID, f.Workload).Scan(&stoppedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if stoppedAt == 0 {
			return errWorkloadRunning
		}
		var live int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM objects WHERE tenant_id=? AND workload=? AND "+liveSQL), f.TenantID, f.Workload).Scan(&live); err != nil {
			return err
		}
		var held int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM leases WHERE name=? AND holder<>'' AND expires_at>=?"),
			LeaseName(f.TenantID, f.Workload), f.Now).Scan(&held); err != nil {
			return err
		}
		if live > 0 || held > 0 {
			return errWorkloadRunning
		}
		if out.Hosts, err = s.column(ctx, tx, "SELECT DISTINCT host_id FROM deployments WHERE tenant_id=? AND workload=? AND host_id<>'' ORDER BY host_id",
			f.TenantID, f.Workload); err != nil {
			return err
		}
		for _, id := range f.Objects {
			res, err := tx.ExecContext(ctx, s.q("DELETE FROM objects WHERE id=? AND tenant_id=? AND workload=? AND status IN (?,?)"),
				id, f.TenantID, f.Workload, StatusKilled, StatusFailed)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			res, err = tx.ExecContext(ctx, s.q("DELETE FROM revocations WHERE object_id=?"), id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			out.Counts["revocations"] += n
			out.Objects = append(out.Objects, id)
		}
		if len(out.Objects) > 0 {
			out.Counts["objects"] = int64(len(out.Objects))
		}
		dels := []struct {
			key  string
			q    string
			args []any
		}{
			{"deployments", "DELETE FROM deployments WHERE tenant_id=? AND workload=?", []any{f.TenantID, f.Workload}},
			{"cronLast", "DELETE FROM workload_cron_last WHERE tenant_id=? AND workload=?", []any{f.TenantID, f.Workload}},
			{"workloadPublic", "DELETE FROM workload_public WHERE tenant_id=? AND workload=?", []any{f.TenantID, f.Workload}},
			{"publicNames", "DELETE FROM public_names WHERE tailnet=? AND name=? AND tenant_id=?", []any{f.PublicTailnet, f.PublicName, f.TenantID}},
		}
		for _, d := range dels {
			res, err := tx.ExecContext(ctx, s.q(d.q), d.args...)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				out.Counts[d.key] = n
			}
		}
		if err := s.forgetWorkloadDataTx(ctx, tx, f, &out); err != nil { // its stores and queues
			return err
		}
		// The lease row stays (released): epochs stay monotonic, which
		// hosts' DO storage records and fencing rely on (ReleaseLease).
		for _, h := range out.Hosts {
			if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO workload_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)
				ON CONFLICT (host_id, tenant_id, workload) DO NOTHING`), h, f.TenantID, f.Workload, f.Now); err != nil {
				return err
			}
		}
		out.Counts["hostsToPurge"] = int64(len(out.Hosts))
		return nil
	})
	return out, err
}

func (s *SQLStore) WorkloadPurges(ctx context.Context, hostID string) ([]workloadPurge, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT tenant_id, workload FROM workload_purges WHERE host_id=? ORDER BY created_at, tenant_id, workload"), hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []workloadPurge
	for rows.Next() {
		var p workloadPurge
		if err := rows.Scan(&p.TenantID, &p.Workload); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *SQLStore) PendingWorkloadPurges(ctx context.Context, tenantID, workload string) ([]string, error) {
	return s.column(ctx, s.db, "SELECT host_id FROM workload_purges WHERE tenant_id=? AND workload=? ORDER BY host_id", tenantID, workload)
}

func (s *SQLStore) AckWorkloadPurge(ctx context.Context, hostID, tenantID, workload string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.q("DELETE FROM workload_purges WHERE host_id=? AND tenant_id=? AND workload=?"), hostID, tenantID, workload)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLStore) HasDeployments(ctx context.Context, tenantID, workload string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM deployments WHERE tenant_id=? AND workload=?"), tenantID, workload).Scan(&n)
	return n > 0, err
}
