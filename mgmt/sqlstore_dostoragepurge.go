package mgmt

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ---- DO storage purge and stale copies (issue #834) ----
//
// PurgeWorkloadStorage queues a do_storage_purges row for every host a
// stopped workload's deployments ran on
// (migrations/202612130000_do_storage_purges.sql). DOStorageLeases reads
// the lease columns that say whose copy of a workload's DO storage is
// current (leasesince.go).

// doStoragePurgeRow is one pending DO storage purge on a host.
type doStoragePurgeRow struct {
	TenantID  string
	Workload  string
	CreatedAt int64 // when it was asked for (Unix ms)
}

// doStorageLease is what a workload's lease row says about its DO storage:
// Holder is the host holding it ("" when released), LastHolder the host
// that held it last (a release keeps it) and Since the epoch at which the
// lease came to that host from another one (0: not known).
type doStorageLease struct {
	Holder     string
	LastHolder string
	Since      int64
}

// doStoragePurgeStore is implemented by SQLStore.
type doStoragePurgeStore interface {
	// PurgeWorkloadStorage queues a DO storage purge of the workload for
	// every host a deployment of it ran on, at now, and returns the hosts.
	// ErrNotFound if it has no deployment; errWorkloadRunning if its latest
	// deployment is not stopped, a live object remains, or its lease is held.
	PurgeWorkloadStorage(ctx context.Context, tenantID, workload string, now int64) ([]string, error)
	// DOStoragePurges lists the DO storage purges hostID has not done yet.
	DOStoragePurges(ctx context.Context, hostID string) ([]doStoragePurgeRow, error)
	// PendingDOStoragePurges lists the hosts that have not done the workload's DO storage purge yet.
	PendingDOStoragePurges(ctx context.Context, tenantID, workload string) ([]string, error)
	// AckDOStoragePurge records that hostID did the purge (ok: it was pending).
	AckDOStoragePurge(ctx context.Context, hostID, tenantID, workload string) (bool, error)
	// DeployedSince reports whether the workload has a deployment created after since (Unix ms).
	DeployedSince(ctx context.Context, tenantID, workload string, since int64) (bool, error)
	// DOStorageLeases reads the lease rows of names (LeaseName) of
	// workloads that had a deployment on hostID; any other name is left
	// out, so a host learns nothing about workloads that never ran on it.
	DOStorageLeases(ctx context.Context, hostID string, names []string) (map[string]doStorageLease, error)
}

func (s *SQLStore) PurgeWorkloadStorage(ctx context.Context, tenantID, workload string, now int64) ([]string, error) {
	var hosts []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var stoppedAt int64
		err := tx.QueryRowContext(ctx, s.q(`SELECT stopped_at FROM deployments WHERE tenant_id=? AND workload=?
			ORDER BY created_at DESC, id DESC LIMIT 1`), tenantID, workload).Scan(&stoppedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if stoppedAt == 0 {
			return errWorkloadRunning
		}
		var live, held int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM objects WHERE tenant_id=? AND workload=? AND "+liveSQL), tenantID, workload).Scan(&live); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM leases WHERE name=? AND holder<>'' AND expires_at>=?"),
			LeaseName(tenantID, workload), now).Scan(&held); err != nil {
			return err
		}
		if live > 0 || held > 0 {
			return errWorkloadRunning
		}
		if hosts, err = s.column(ctx, tx, "SELECT DISTINCT host_id FROM deployments WHERE tenant_id=? AND workload=? AND host_id<>'' ORDER BY host_id",
			tenantID, workload); err != nil {
			return err
		}
		for _, h := range hosts {
			if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO do_storage_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)
				ON CONFLICT (host_id, tenant_id, workload) DO UPDATE SET created_at=excluded.created_at`), h, tenantID, workload, now); err != nil {
				return err
			}
		}
		return nil
	})
	return hosts, err
}

func (s *SQLStore) DOStoragePurges(ctx context.Context, hostID string) ([]doStoragePurgeRow, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT tenant_id, workload, created_at FROM do_storage_purges WHERE host_id=? ORDER BY created_at, tenant_id, workload"), hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []doStoragePurgeRow
	for rows.Next() {
		var p doStoragePurgeRow
		if err := rows.Scan(&p.TenantID, &p.Workload, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *SQLStore) PendingDOStoragePurges(ctx context.Context, tenantID, workload string) ([]string, error) {
	return s.column(ctx, s.db, "SELECT host_id FROM do_storage_purges WHERE tenant_id=? AND workload=? ORDER BY host_id", tenantID, workload)
}

func (s *SQLStore) AckDOStoragePurge(ctx context.Context, hostID, tenantID, workload string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.q("DELETE FROM do_storage_purges WHERE host_id=? AND tenant_id=? AND workload=?"), hostID, tenantID, workload)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLStore) DeployedSince(ctx context.Context, tenantID, workload string, since int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM deployments WHERE tenant_id=? AND workload=? AND created_at>?"), tenantID, workload, since).Scan(&n)
	return n > 0, err
}

func (s *SQLStore) DOStorageLeases(ctx context.Context, hostID string, names []string) (map[string]doStorageLease, error) {
	out := map[string]doStorageLease{}
	if len(names) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(names)+1)
	for _, n := range names {
		args = append(args, n)
	}
	args = append(args, hostID)
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT l.name, l.holder, l.last_holder, l.since_epoch FROM leases l WHERE l.name IN (?`+strings.Repeat(",?", len(names)-1)+`)
		AND EXISTS (SELECT 1 FROM deployments d WHERE d.host_id=? AND d.tenant_id || '/' || d.workload = l.name)`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var l doStorageLease
		if err := rows.Scan(&name, &l.Holder, &l.LastHolder, &l.Since); err != nil {
			return nil, err
		}
		out[name] = l
	}
	return out, rows.Err()
}
