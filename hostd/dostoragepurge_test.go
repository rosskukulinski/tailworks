package hostd

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// doStorageTestHost is a Host with a data dir and no mgmt.
func doStorageTestHost(t *testing.T, bucket *dobucket.Config) *Host {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &Host{cfg: Config{DataDir: t.TempDir()}, log: slog.New(slog.DiscardHandler), ctx: ctx,
		tenants: map[string]*tenant{}, workloads: map[string]*workload{}, objects: map[string]*object{}}
	if bucket != nil {
		h.cfg.DOBucket = bucket
	}
	return h
}

// doStorageFiles writes a workload's DO storage (do/, do.img, do.epoch at
// epoch; no do.epoch if epoch is 0) and another file of the workload, and
// returns their paths: the storage first, the other file last.
func doStorageFiles(t *testing.T, h *Host, tenantID, name string, epoch int64) []string {
	t.Helper()
	dir := filepath.Join(h.tenantDir(tenantID), "workloads", name)
	files := []string{filepath.Join(dir, "do", "Room", "db.sqlite"), filepath.Join(dir, "do.img")}
	if epoch > 0 {
		files = append(files, filepath.Join(dir, "do.epoch"))
	}
	files = append(files, filepath.Join(dir, "other", "state"))
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		data := []byte("data")
		if filepath.Base(f) == "do.epoch" {
			data = []byte(`{"v":1,"epoch":` + strconv.FormatInt(epoch, 10) + `}`)
		}
		if err := os.WriteFile(f, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// checkDOStorage fails unless the storage files are gone (gone) or all
// there (!gone); the workload's other file always stays.
func checkDOStorage(t *testing.T, files []string, gone bool) {
	t.Helper()
	for i, f := range files {
		_, err := os.Stat(f)
		switch {
		case i == len(files)-1 && err != nil:
			t.Errorf("a file that isn't DO storage went: %s (%v)", f, err)
		case i < len(files)-1 && gone && !os.IsNotExist(err):
			t.Errorf("DO storage left: %s (%v)", f, err)
		case i < len(files)-1 && !gone && err != nil:
			t.Errorf("DO storage went: %s (%v)", f, err)
		}
	}
}

// TestPurgeDOStorage (issue #834): a workload listed in the heartbeat
// reply's purgeDOStorage loses its do/, do.img and do.epoch and its keys in
// the DO bucket, and nothing else; not before the first assignment sync,
// nor while it is assigned or running here, nor while the bucket is down
// (retried at the next heartbeat); the purge is reported until mgmt stops
// listing it; an unsafe name is refused.
func TestPurgeDOStorage(t *testing.T) {
	t.Parallel()
	bk := &workloadPurgeBucket{keys: map[string]bool{"tw/tn/gone/obj1": true, "tw/tn/kept/obj2": true}}
	srv := httptest.NewServer(bk)
	defer srv.Close()
	fl := dobucket.Flags{Bucket: "s3://bkt/tw", Endpoint: srv.URL, TimeDivisor: 1}
	bucket, err := fl.Open(func(k string) string {
		return map[string]string{"AWS_ACCESS_KEY_ID": "AK", "AWS_SECRET_ACCESS_KEY": "SK"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	h := doStorageTestHost(t, bucket)
	w := &workload{h: h, tenantID: "tn", name: "gone", status: "active"}
	h.workloads["tn/gone"] = w
	gone, kept := doStorageFiles(t, h, "tn", "gone", 3), doStorageFiles(t, h, "tn", "kept", 3)
	p := mgmtapi.WorkloadPurge{TenantID: "tn", Workload: "gone"}
	try := func(ps ...mgmtapi.WorkloadPurge) []mgmtapi.WorkloadPurge {
		h.purgeDOStorage(ps)
		h.wg.Wait()
		return h.doStoragePurge.done()
	}

	// Before the first sync, and while assigned or running here: kept.
	if got := try(p); len(got) != 0 {
		t.Fatalf("reported before a sync: %v", got)
	}
	h.doStorageGC.setAssigned(map[string]bool{"tn/gone": true})
	if got := try(p); len(got) != 0 {
		t.Fatalf("reported while assigned: %v", got)
	}
	h.doStorageGC.setAssigned(map[string]bool{})
	if got := try(p); len(got) != 0 {
		t.Fatalf("reported while running: %v", got)
	}
	checkDOStorage(t, gone, false)

	// Stopped; the bucket is down: the files go, the purge isn't reported.
	w.status = "stopped"
	bk.down.Store(true)
	if got := try(p, mgmtapi.WorkloadPurge{TenantID: "tn", Workload: "../kept"}, mgmtapi.WorkloadPurge{TenantID: "..", Workload: "kept"}); len(got) != 0 {
		t.Fatalf("reported with the bucket down: %v", got)
	}
	checkDOStorage(t, gone, true)
	bk.down.Store(false)
	if got := try(p); len(got) != 1 || got[0] != p {
		t.Fatalf("reported: %v", got)
	}
	checkDOStorage(t, kept, false)
	if bk.keys["tw/tn/gone/obj1"] || !bk.keys["tw/tn/kept/obj2"] {
		t.Fatalf("bucket keys: %v", bk.keys)
	}
	if h.workloads["tn/gone"] == nil {
		t.Fatal("the workload's entry went: only its storage should")
	}
	// mgmt stops listing it: the report is dropped.
	if got := try(); len(got) != 0 {
		t.Fatalf("reported after the ack: %v", got)
	}
}

// TestStaleDOStorage (issue #834): the host reports its copies of the DO
// storage of workloads not assigned or running here (with a do.epoch), no
// more often than doStorageReportEvery, and deletes the ones mgmt names
// stale that are still unassigned, idle and at the reported epoch.
func TestStaleDOStorage(t *testing.T) {
	t.Parallel()
	h := doStorageTestHost(t, nil)
	h.workloads["tn/active"] = &workload{h: h, tenantID: "tn", name: "active", status: "active"}
	h.workloads["tn/stopped"] = &workload{h: h, tenantID: "tn", name: "stopped", status: "stopped"}
	files := map[string][]string{}
	for name, epoch := range map[string]int64{"active": 2, "assigned": 2, "legacy": 0, "moved": 3, "stopped": 4, "rewritten": 5} {
		files[name] = doStorageFiles(t, h, "tn", name, epoch)
	}

	if got := h.doStorageReport(); got != nil {
		t.Fatalf("reported before a sync: %v", got)
	}
	h.doStorageGC.setAssigned(map[string]bool{"tn/assigned": true})
	got := h.doStorageReport()
	want := []mgmtapi.DOStorageCopy{{TenantID: "tn", Workload: "moved", Epoch: 3}, {TenantID: "tn", Workload: "rewritten", Epoch: 5}, {TenantID: "tn", Workload: "stopped", Epoch: 4}}
	if len(got) != len(want) {
		t.Fatalf("report: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("report: %v, want %v", got, want)
		}
	}
	if got := h.doStorageReport(); got != nil {
		t.Fatalf("reported again within %v: %v", doStorageReportEvery, got)
	}

	// mgmt names some stale; rewritten was written again since (a deploy
	// here), assigned and active are in use.
	if err := h.writeDOEpoch(&workload{h: h, tenantID: "tn", name: "rewritten"}, 6); err != nil {
		t.Fatal(err)
	}
	h.deleteStaleDOStorage([]mgmtapi.DOStorageCopy{
		{TenantID: "tn", Workload: "moved", Epoch: 3},
		{TenantID: "tn", Workload: "stopped", Epoch: 4},
		{TenantID: "tn", Workload: "rewritten", Epoch: 5},
		{TenantID: "tn", Workload: "assigned", Epoch: 2},
		{TenantID: "tn", Workload: "active", Epoch: 2},
		{TenantID: "tn", Workload: "../x", Epoch: 1},
	})
	h.wg.Wait()
	checkDOStorage(t, files["moved"], true)
	checkDOStorage(t, files["stopped"], true)
	for _, name := range []string{"rewritten", "assigned", "active", "legacy"} {
		checkDOStorage(t, files[name], false)
	}
}
