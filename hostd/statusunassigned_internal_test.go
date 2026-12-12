package hostd

import (
	"fmt"
	"testing"
)

// TestDropStatusUnassigned (#835): the status leaves out a workload only
// when the last sync no longer listed it and it is not live.
func TestDropStatusUnassigned(t *testing.T) {
	t.Parallel()
	h := &Host{workloads: map[string]*workload{}}
	for _, k := range []string{"t/undeployed", "t/fenced", "t/failed", "t/racing"} {
		h.workloads[k] = &workload{}
	}
	all := []WorkloadStatus{
		{TenantID: "t", Workload: "undeployed", Status: "stopped", Error: "lease revoked"},
		{TenantID: "t", Workload: "fenced", Status: "stopped", Error: "heartbeat lost"},
		{TenantID: "t", Workload: "failed", Status: "failed"},
		{TenantID: "t", Workload: "racing", Status: "active"}, // unassigned, not yet stopped
		{TenantID: "t", Workload: "new", Status: ""},          // assigned after the sync
	}
	names := func(wls []WorkloadStatus) string {
		var s []string
		for _, w := range wls {
			s = append(s, w.Workload)
		}
		return fmt.Sprint(s)
	}
	// Before any sync: everything.
	if got := names(h.dropStatusUnassigned(append([]WorkloadStatus(nil), all...))); got != "[undeployed fenced failed racing new]" {
		t.Fatalf("before a sync: %s", got)
	}
	h.setStatusUnassigned(map[string]bool{"t/fenced": true})
	if got := names(h.dropStatusUnassigned(append([]WorkloadStatus(nil), all...))); got != "[fenced racing new]" {
		t.Fatalf("after a sync listing only t/fenced: %s", got)
	}
	// Redeployed: the next sync lists it again.
	h.setStatusUnassigned(map[string]bool{"t/fenced": true, "t/undeployed": true})
	if got := names(h.dropStatusUnassigned(append([]WorkloadStatus(nil), all...))); got != "[undeployed fenced racing new]" {
		t.Fatalf("after a redeploy: %s", got)
	}
}
