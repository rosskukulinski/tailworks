package mgmt

import (
	"context"
	"database/sql"
	"errors"
)

// workload_cron_last (cronlast.go, #600): one row per (tenant, workload)
// with the latest cron minute a host reported for it.

func (s *SQLStore) AdvanceCronLast(ctx context.Context, hostID, deploymentID string, minute int64) error {
	// One statement: the deployment must be on hostID (a host only reports
	// its own), and the row only moves forward, so the heartbeats that
	// repeat a minute every 3 s write nothing.
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO workload_cron_last (tenant_id, workload, minute)
		SELECT tenant_id, workload, ? FROM deployments WHERE id=? AND host_id=?
		ON CONFLICT (tenant_id, workload) DO UPDATE SET minute=excluded.minute
		WHERE workload_cron_last.minute < excluded.minute`), minute, deploymentID, hostID)
	return err
}

func (s *SQLStore) CronLast(ctx context.Context, tenantID, workload string) (int64, error) {
	var ms int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT minute FROM workload_cron_last WHERE tenant_id=? AND workload=?"),
		tenantID, workload).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return ms, err
}
