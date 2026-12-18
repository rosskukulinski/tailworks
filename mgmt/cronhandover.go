package mgmt

import (
	"context"
	"time"
)

// Cron handover on a planned move (#1130).
//
// workload_cron_last (cronlast.go, #600) learns the old host's last cron
// minute from its heartbeats, every 3 s. A minute it ran in the few
// seconds before a planned move (`tw deploy --replace`, a drain) wasn't
// reported yet, so the new host ran it again. So a planned move asks the
// old host for the minute just before it moves the lease (POST
// /v1/push/cron-handover, hostd/cronhandover.go), stores it, and the new
// host's assignment carries it as before. The old host stops the
// workload's triggers when it answers, so it runs no later minute either.
//
// Only a bundle with cron triggers pays the round trip. An old host that
// doesn't answer within PushTimeout leaves the move as it was before: it
// goes ahead with what the heartbeats reported. An unplanned takeover (the
// old host died or was cut off) has no handover and stays at least once
// for a run within a heartbeat of the failure.

// cronHandoverRequest / cronHandoverResponse are hostd's
// cronHandoverRequest / cronHandoverResponse (hostd/cronhandover.go).
type cronHandoverRequest struct {
	TenantID string `json:"tenantID"`
	Workload string `json:"workload"`
	Epoch    int64  `json:"epoch"`
	Release  bool   `json:"release,omitempty"`
}

type cronHandoverResponse struct {
	DeploymentID string `json:"deploymentID,omitempty"`
	CronLast     int64  `json:"cronLast,omitempty"`
}

// cronHandover takes the workload's last cron minute from holder, which
// holds it at epoch and is about to lose it, and stores it. It reports
// whether holder answered (and so stopped the workload's triggers): the
// caller then releases it if the move fails (cronHandoverRelease).
func (m *Mgmt) cronHandover(ctx context.Context, tenantID, workload, holder string, epoch int64, bundle []byte) bool {
	if crons, err := BundleCrons(bundle); err != nil || len(crons) == 0 {
		return false // no triggers on the new host: nothing to run twice
	}
	pctx, cancel := context.WithTimeout(ctx, m.cfg.PushTimeout)
	defer cancel()
	var res cronHandoverResponse
	if err := m.pushJSON(pctx, holder, "/v1/push/cron-handover",
		cronHandoverRequest{TenantID: tenantID, Workload: workload, Epoch: epoch}, &res); err != nil {
		m.log.Info("cron: the old host didn't hand over the workload's last minute; moving with the last one its heartbeat reported",
			"tenant", tenantID, "workload", workload, "host", holder, "err", err)
		return false
	}
	m.recordCronLast(ctx, holder, DeploymentStatus{DeploymentID: res.DeploymentID, CronLast: res.CronLast})
	return true
}

// cronHandoverRelease tells holder the move didn't happen, so it runs the
// workload's triggers again (best effort; its hold ends by itself).
func (m *Mgmt) cronHandoverRelease(tenantID, workload, holder string, epoch int64) {
	ctx, cancel := context.WithTimeout(context.Background(), max(m.cfg.PushTimeout, time.Second))
	defer cancel()
	if err := m.pushJSON(ctx, holder, "/v1/push/cron-handover",
		cronHandoverRequest{TenantID: tenantID, Workload: workload, Epoch: epoch, Release: true}, nil); err != nil {
		m.log.Info("cron: releasing the old host's hold failed (it ends by itself)", "tenant", tenantID, "workload", workload, "host", holder, "err", err)
	}
}
