package hostd

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// TestDOStorageMoveBack (#565, #577): a deploy discards the workload's DO
// storage (and its pending approvals) only when it is from an earlier run
// of the lease on this host, that is when do.epoch is below the
// assignment's leaseSince. A restart or redeploy in the same run, an
// undeploy then a deploy again here (same run: mgmt keeps leaseSince),
// storage from before do.epoch existed and an older mgmt (leaseSince 0)
// keep it.
func TestDOStorageMoveBack(t *testing.T) {
	t.Parallel()
	h, _ := ctrHost(t, nil)
	w := &workload{h: h, tenantID: "tn", name: "app"}
	dir := h.doStorageDir(w)
	obj := filepath.Join(dir, "do", "Host_Room", "r.sqlite")
	img := filepath.Join(dir, "do.img")
	seed := func() {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(obj), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{obj, img} {
			if err := os.WriteFile(f, []byte("state"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	deploy := func(step string, epoch, since int64, wantKept bool, wantEpoch int64) {
		t.Helper()
		if err := h.prepareDOStorage(w, mgmtapi.Assignment{Epoch: epoch, LeaseSince: since}); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if kept := exists(obj) && exists(img); kept != wantKept {
			t.Fatalf("%s: storage kept %v, want %v", step, kept, wantKept)
		}
		if e, ok := h.readDOEpoch(w); !ok || e != wantEpoch {
			t.Fatalf("%s: do.epoch %d %v, want %d", step, e, ok, wantEpoch)
		}
	}

	seed()
	deploy("storage without do.epoch (an older release)", 3, 3, true, 3)
	deploy("restart in the same run", 3, 3, true, 3)
	deploy("undeploy, then deploy again here (the run goes on)", 4, 3, true, 4)
	deploy("older mgmt (no leaseSince)", 5, 0, true, 5)

	// A pending approval of the workload, a decided one, another workload's.
	s := h.approvals()
	now := time.Now()
	s.mu.Lock()
	for _, a := range []*Approval{
		{TenantID: "tn", Workload: "app", Workflow: "wf", Instance: "i1", Step: "s", Status: ApprovalPending, RequestedAt: now},
		{TenantID: "tn", Workload: "app", Workflow: "wf", Instance: "i2", Step: "s", Status: ApprovalApproved, RequestedAt: now},
		{TenantID: "tn", Workload: "other", Workflow: "wf", Instance: "i3", Step: "s", Status: ApprovalPending, RequestedAt: now},
	} {
		s.m[a.key()] = a
	}
	s.mu.Unlock()

	deploy("move away (epoch 6, h2) and back at 7", 7, 7, false, 7)
	if exists(filepath.Join(dir, "do")) {
		t.Fatal("stale do directory left behind")
	}
	var left []string
	for _, a := range h.ListApprovals("tn", false) {
		left = append(left, a.Workload+"/"+a.Instance+"/"+a.Status)
	}
	sort.Strings(left)
	if strings.Join(left, " ") != "app/i2/approved other/i3/pending" {
		t.Fatalf("approvals after the discard: %v (want the decided one and the other workload's)", left)
	}

	seed()
	deploy("restart after the move back", 7, 7, true, 7)

	// Never under a running instance.
	w.active = &instance{}
	deploy("stale, but an instance is running", 9, 9, true, 9)
}
