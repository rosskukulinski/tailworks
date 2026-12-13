package hostd

import (
	"context"
	"encoding/xml"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/hostd/r2"
)

// workloadPurgeBucket is a minimal S3 bucket: list and delete, or 503 for
// everything while down is set.
type workloadPurgeBucket struct {
	down atomic.Bool
	mu   sync.Mutex
	keys map[string]bool
}

func (b *workloadPurgeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if b.down.Load() {
		w.WriteHeader(503)
		return
	}
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/bkt"), "/")
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case r.Method == "GET" && key == "":
		var out struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []struct{ Key string }
		}
		for k := range b.keys {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				out.Contents = append(out.Contents, struct{ Key string }{k})
			}
		}
		xml.NewEncoder(w).Encode(out)
	case r.Method == "DELETE":
		delete(b.keys, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

// TestPurgeForgottenWorkload (issue #840): a workload listed in the
// heartbeat reply's purgeWorkloads loses its entry, its dir (DO storage
// included) and its keys in the DO bucket; the tenant's other workload
// keeps its own; a failure (the bucket down) is retried at the next
// heartbeat; the purge is reported until mgmt stops listing it; an unsafe
// name is refused.
func TestPurgeForgottenWorkload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bk := &workloadPurgeBucket{keys: map[string]bool{"tw/tn/gone/obj1": true, "tw/tn/gone/do/obj2": true, "tw/tn/kept/obj3": true}}
	srv := httptest.NewServer(bk)
	defer srv.Close()
	fl := dobucket.Flags{Bucket: "s3://bkt/tw", Endpoint: srv.URL, TimeDivisor: 1}
	bucket, err := fl.Open(func(k string) string {
		return map[string]string{"AWS_ACCESS_KEY_ID": "AK", "AWS_SECRET_ACCESS_KEY": "SK"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{cfg: Config{DataDir: dir, DOBucket: bucket, R2: &r2.FS{Root: filepath.Join(dir, "r2")}}, log: slog.New(slog.DiscardHandler), ctx: ctx,
		tenants: map[string]*tenant{}, workloads: map[string]*workload{}, objects: map[string]*object{}}
	h.ctr = newCtrManager(h)
	h.workloads["tn/gone"] = &workload{h: h, tenantID: "tn", name: "gone", status: "stopped"}
	h.workloads["tn/kept"] = &workload{h: h, tenantID: "tn", name: "kept", status: "stopped"}
	files := func(w string) []string {
		return []string{
			filepath.Join(h.tenantDir("tn"), "workloads", w, "do", "Room", "db.sqlite"),
			filepath.Join(h.tenantDir("tn"), "workloads", w, "do.epoch"),
			filepath.Join(dir, "r2", "t", "tn", "w", w, "b", "bkt", r2.NewID()), // its R2 blobs (workloadpurge_r2.go)
			h.RequestLogPath("tn", w),
			h.RequestLogPath("tn", w) + ".1",
		}
	}
	goneFiles, keptFiles := files("gone"), files("kept")
	for _, fs := range [][]string{goneFiles, keptFiles} {
		for _, f := range fs {
			if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	gone := mgmtapi.WorkloadPurge{TenantID: "tn", Workload: "gone"}

	// The bucket is down: the files go, but the purge isn't reported.
	bk.down.Store(true)
	h.purgeWorkloads([]mgmtapi.WorkloadPurge{gone, {TenantID: "tn", Workload: "../kept"}, {TenantID: "..", Workload: "kept"}})
	h.wg.Wait()
	if got := h.purge.purgedWorkloads(); len(got) != 0 {
		t.Fatalf("reported with the bucket down: %v", got)
	}
	// Next heartbeat, the bucket answers: done.
	bk.down.Store(false)
	h.purgeWorkloads([]mgmtapi.WorkloadPurge{gone})
	h.wg.Wait()
	if got := h.purge.purgedWorkloads(); len(got) != 1 || got[0] != gone {
		t.Fatalf("reported: %v", got)
	}
	if _, err := os.Stat(filepath.Join(h.tenantDir("tn"), "workloads", "gone")); !os.IsNotExist(err) {
		t.Errorf("workload dir left: %v", err)
	}
	for _, f := range goneFiles {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("forgotten workload's file left: %s (%v)", f, err)
		}
	}
	for _, f := range keptFiles {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("another workload's file went: %s (%v)", f, err)
		}
	}
	if h.workloads["tn/gone"] != nil || h.workloads["tn/kept"] == nil {
		t.Fatalf("workloads: %v", h.workloads)
	}
	if bk.keys["tw/tn/gone/obj1"] || bk.keys["tw/tn/gone/do/obj2"] || !bk.keys["tw/tn/kept/obj3"] {
		t.Fatalf("bucket keys: %v", bk.keys)
	}
	// Listed again (the report was lost): purged again, still reported.
	h.purgeWorkloads([]mgmtapi.WorkloadPurge{gone})
	h.wg.Wait()
	if got := h.purge.purgedWorkloads(); len(got) != 1 {
		t.Fatalf("reported: %v", got)
	}
	// mgmt stops listing it: the report is dropped.
	h.purgeWorkloads(nil)
	if got := h.purge.purgedWorkloads(); len(got) != 0 {
		t.Fatalf("reported after the ack: %v", got)
	}
	// A replica's purge leaves its group's R2 blobs: they are the group's.
	h.purgeWorkloads([]mgmtapi.WorkloadPurge{{TenantID: "tn", Workload: "kept--r2"}})
	h.wg.Wait()
	if _, err := os.Stat(keptFiles[2]); err != nil {
		t.Errorf("a replica's purge removed its group's R2 blob: %v", err)
	}
}
