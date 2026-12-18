package hostd

import (
	"encoding/json"
	"net/http"
	"time"
)

// Cron handover on a planned move (#1130).
//
// The host a workload moves to starts from the last cron minute mgmt
// knows (cronseed.go, #600), which mgmt learns from heartbeats. A minute
// run less than a heartbeat before a planned move (`tw deploy --replace`,
// a drain) wasn't reported yet, so the new host ran it again. Now mgmt
// asks this host for the workload's last minute just before it moves the
// lease (POST /v1/push/cron-handover), and this host stops running the
// workload's triggers from that moment: a minute it hasn't run by then is
// the new host's. The hold lasts until the workload comes back at a later
// epoch, mgmt releases it (the move failed), or cronHandoverHold passes.
//
// An unplanned takeover (the host died or was cut off) has no handover:
// a minute run within a heartbeat of it may run again on the new host
// (docs/cron-triggers.md "Delivery").

// cronHandoverHold bounds a hold mgmt never released: by then the host
// has either synced its assignments (the workload is gone) or gone
// FenceAfter without a heartbeat, which stops its triggers anyway.
func (h *Host) cronHandoverHold() time.Duration {
	if h.cfg.FenceAfter > DefaultFenceAfter {
		return h.cfg.FenceAfter
	}
	return DefaultFenceAfter
}

// cronHandoverRequest is POST /v1/push/cron-handover's body.
type cronHandoverRequest struct {
	TenantID string `json:"tenantID"`
	Workload string `json:"workload"`
	// Epoch is the lease epoch mgmt is moving the workload from. The hold
	// covers this host's copy at that epoch or older, not a later one.
	Epoch int64 `json:"epoch"`
	// Release ends the hold: the move did not happen.
	Release bool `json:"release,omitempty"`
}

// cronHandoverResponse: the workload's last cron minute here (Unix ms;
// 0 = none, or the workload is not here) and the deployment it ran under.
type cronHandoverResponse struct {
	DeploymentID string `json:"deploymentID,omitempty"`
	CronLast     int64  `json:"cronLast,omitempty"`
}

// cronHandoverHandler is POST /v1/push/cron-handover (mgmt, during a planned move).
func (h *Host) cronHandoverHandler(rw http.ResponseWriter, r *http.Request) {
	var req cronHandoverRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID == "" || req.Workload == "" || req.Epoch <= 0 {
		writeAPIError(rw, &apiError{Code: "bad_request", Detail: "tenantID, workload and epoch required"})
		return
	}
	writeJSON(rw, 200, h.cronHandover(req))
}

func (h *Host) cronHandover(req cronHandoverRequest) cronHandoverResponse {
	h.mu.Lock()
	w := h.workloads[req.TenantID+"/"+req.Workload]
	h.mu.Unlock()
	if w == nil {
		return cronHandoverResponse{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if req.Release {
		if w.cronHoldEpoch == req.Epoch {
			w.cronHoldEpoch, w.cronHoldUntil = 0, time.Time{}
		}
		return cronHandoverResponse{}
	}
	// cronDue takes w.mu too: a run that started before this is in
	// w.cronLast, and none starts after it.
	w.cronHoldEpoch, w.cronHoldUntil = req.Epoch, time.Now().Add(h.cronHandoverHold())
	if w.cronLast.IsZero() {
		w.cronLast = h.cronLasts.load(w.tenantID+"/"+w.name, h.now()) // cronlast.go (#594)
	}
	res := cronHandoverResponse{DeploymentID: w.deploymentID}
	if !w.cronLast.IsZero() {
		res.CronLast = w.cronLast.UnixMilli()
	}
	h.log.Info("cron: handing the workload's triggers over (planned move)", "workload", w.tenantID+"/"+w.name,
		"epoch", req.Epoch, "lastMinute", w.cronLast)
	return res
}

// cronHeld reports whether a handover stops w's triggers here now.
// Caller holds w.mu.
func (w *workload) cronHeld() bool {
	return w.cronHoldEpoch != 0 && w.epoch <= w.cronHoldEpoch && time.Now().Before(w.cronHoldUntil)
}
