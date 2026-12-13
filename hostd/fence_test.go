package hostd

import (
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// TestMM_F9_FenceStatefulOnly (ADR-028 §3): heartbeat loss stops only
// workloads whose assignment says fence; a missing field (older mgmt) fences.
func TestMM_F9_FenceStatefulOnly(t *testing.T) {
	t.Parallel()
	h := &Host{workloads: map[string]*workload{}}
	add := func(name string, fence *bool) {
		w := &workload{h: h, name: name}
		w.wantDeploy(mgmtapi.Assignment{DeploymentID: "d-" + name, Workload: name, Fence: fence})
		h.workloads["t/"+name] = w
	}
	yes, no := true, false
	add("stateful", &yes)
	add("stateless", &no)
	add("older-mgmt", nil)
	got := map[string]bool{}
	for _, w := range h.fenceTargets() {
		got[w.name] = true
	}
	if !got["stateful"] || !got["older-mgmt"] || got["stateless"] || len(got) != 2 {
		t.Fatalf("fence targets = %v, want stateful and older-mgmt only", got)
	}
}

// The host must stop serving before mgmt can hand its lease to another host:
// New applies DefaultFenceAfter and refuses more than MaxFenceAfter. The
// constants' relation to the lease (MaxFenceAfter + mgmt.FenceMargin ≤
// mgmt.NamespaceLeaseTTL) is asserted with the other timing relations in
// mgmt's TestTimingRelations.
func TestFenceBelowLease(t *testing.T) {
	t.Parallel()
	base := Config{HostID: "h", Mgmt: &mgmtapi.Client{}, DataDir: t.TempDir(), WorkerdBin: "/bin/true"}
	h, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	if h.cfg.FenceAfter != DefaultFenceAfter {
		t.Fatalf("default FenceAfter = %v, want %v", h.cfg.FenceAfter, DefaultFenceAfter)
	}
	base.FenceAfter = 50 * time.Second
	if _, err := New(base); err == nil || !strings.Contains(err.Error(), "FenceAfter") {
		t.Fatalf("FenceAfter above the max must be refused, got %v", err)
	}
}
