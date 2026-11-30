package mgmt

import (
	"context"
	"time"
)

// Cron's last minute, across hosts (issue #600).
//
// hostd keeps the last minute whose cron triggers it evaluated, per
// workload (hostd/cronlast.go), so a wall clock stepped back doesn't rerun
// a minute. That memory is per host: after a move, a host whose clock is
// behind the old host's (or steps back soon after) ran a minute the old
// host had run. So each heartbeat reports the minute
// (DeploymentReport.cronLast), mgmt keeps the latest per (tenant, workload)
// in workload_cron_last, and the workload's assignment hands it to the
// host it moves to (Assignment.cronLast), which starts from it. That holds
// "once per minute" across a move up to the old host's last heartbeat (3 s).

// cronLastAheadMax bounds how far ahead of mgmt's clock a reported minute
// may be. A host whose clock is that fast would hold every later host's
// triggers back until the real time caught up; the report is dropped.
// hostd applies the same bound to what it is handed (hostd.cronLastAhead).
const cronLastAheadMax = 15 * time.Minute

// cronLastStore is implemented by SQLStore.
type cronLastStore interface {
	// AdvanceCronLast raises the workload's last cron minute to minute
	// (Unix ms), if deploymentID is a deployment on hostID and minute is
	// later than the stored one. It writes nothing otherwise.
	AdvanceCronLast(ctx context.Context, hostID, deploymentID string, minute int64) error
	// CronLast is the workload's last cron minute (Unix ms; 0 = none).
	CronLast(ctx context.Context, tenantID, workload string) (int64, error)
}

// recordCronLast stores a heartbeat's reported cron minute.
func (m *Mgmt) recordCronLast(ctx context.Context, hostID string, d DeploymentStatus) {
	cs, ok := m.store.(cronLastStore)
	if !ok || d.CronLast <= 0 || d.DeploymentID == "" {
		return
	}
	if d.CronLast > m.now().Add(cronLastAheadMax).UnixMilli() {
		m.log.Warn("cron: reported last minute is far ahead of mgmt's clock (the host's clock is fast?); not keeping it",
			"host", hostID, "deployment", d.DeploymentID, "cronLast", time.UnixMilli(d.CronLast).UTC())
		return
	}
	if err := cs.AdvanceCronLast(ctx, hostID, d.DeploymentID, d.CronLast); err != nil {
		m.log.Warn("cron: last minute not stored", "host", hostID, "deployment", d.DeploymentID, "err", err)
	}
}

// cronLastFor is the workload's last cron minute for its assignment (0 = none).
func (m *Mgmt) cronLastFor(ctx context.Context, tenantID, workload string) int64 {
	cs, ok := m.store.(cronLastStore)
	if !ok {
		return 0
	}
	ms, err := cs.CronLast(ctx, tenantID, workload)
	if err != nil {
		m.log.Warn("cron: last minute not read", "tenant", tenantID, "workload", workload, "err", err)
		return 0
	}
	return ms
}
