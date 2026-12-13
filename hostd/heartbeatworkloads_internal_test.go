package hostd

import "testing"

// TestHeartbeatWorkloads (#837): the heartbeat reports the host's active
// deployments (the ones that hold a lease: active, starting, crash-looping)
// next to its ready objects (liveNodes), which count Durable Objects too.
func TestHeartbeatWorkloads(t *testing.T) {
	t.Parallel()
	h, _ := ctrHost(t, nil)
	for name, status := range map[string]string{"a": "active", "b": "starting", "c": statusCrashloop, "d": "failed", "e": "stopped"} {
		w := ctrInst(h, "tn", name).w
		w.deploymentID, w.status = "dp_"+name, status
	}
	ctrInst(h, "tn", "undeployed") // no deployment yet: not reported
	h.mu.Lock()
	for _, id := range []string{"o1", "o2", "o3"} {
		h.objects[id] = &object{ID: id, Status: statusReady}
	}
	h.objects["o4"] = &object{ID: "o4", Status: "starting"}
	h.mu.Unlock()
	req := h.heartbeatRequest()
	if req.Workloads != 3 || req.LiveNodes != 3 || len(req.Deployments) != 5 || len(req.Leases) != 3 {
		t.Fatalf("heartbeat: workloads %d (want 3), liveNodes %d (want 3), %d deployments, %d leases", req.Workloads, req.LiveNodes, len(req.Deployments), len(req.Leases))
	}
}
