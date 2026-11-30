package hostd

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

func doApp(t *testing.T, withDO bool) *bundle.App {
	t.Helper()
	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name":"g","main":"index.js","compatibility_date":"2026-04-01"}`),
		"index.js":       []byte(`export default { fetch() { return new Response("ok") } }`),
	}
	if withDO {
		files["wrangler.jsonc"] = []byte(`{"name":"g","main":"index.js","compatibility_date":"2026-04-01",
			"durable_objects":{"bindings":[{"name":"C","class_name":"Counter"}]},
			"migrations":[{"tag":"v1","new_sqlite_classes":["Counter"]}]}`)
		files["index.js"] = []byte(`import { DurableObject } from "cloudflare:workers";
export class Counter extends DurableObject {}
export default { fetch() { return new Response("ok") } }`)
	}
	app, err := bundle.Parse(files)
	if err != nil {
		t.Fatal(err)
	}
	if gen.HasDurableObjects(app) != withDO {
		t.Fatalf("HasDurableObjects = %v, want %v", !withDO, withDO)
	}
	return app
}

func testBucket(t *testing.T) *dobucket.Config {
	t.Helper()
	c, err := (&dobucket.Flags{Bucket: "s3://bkt/tw", Endpoint: "http://127.0.0.1:1", Region: "us-east-1", TimeDivisor: 1}).Open(func(k string) string {
		return map[string]string{"AWS_ACCESS_KEY_ID": "k", "AWS_SECRET_ACCESS_KEY": "s"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDOClusterSetup: which workloads replicate their DO storage.
func TestDOClusterSetup(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	setup := func(b *dobucket.Config, app *bundle.App, tier, doDir string) (*doCluster, *workload, gen.Options) {
		t.Helper()
		h := &Host{cfg: Config{DOBucket: b}, log: log}
		w := &workload{h: h, tenantID: "tn_1", name: "g"}
		o := gen.Options{DOStorage: doDir}
		dc, err := h.doClusterSetup(w, app, tier, &o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dc.close)
		return dc, w, o
	}
	empty := t.TempDir()

	// No bucket: nothing changes, nothing is reported.
	if dc, w, o := setup(nil, doApp(t, true), bundle.TierProcess, empty); dc != nil || o.Cluster != nil || w.doReplication() != nil {
		t.Fatalf("no bucket: %+v %+v %+v", dc, o.Cluster, w.doReplication())
	}
	b := testBucket(t)
	// A stateless Worker: nothing to replicate, nothing reported.
	if dc, w, _ := setup(b, doApp(t, false), bundle.TierProcess, empty); dc != nil || w.doReplication() != nil {
		t.Fatal("a Worker without Durable Objects replicates")
	}
	// Durable Objects on an empty directory: replicated, through the proxy.
	dc, w, o := setup(b, doApp(t, true), bundle.TierProcess, empty)
	if dc == nil || o.Cluster == nil {
		t.Fatal("not replicated")
	}
	if o.Cluster.Bucket != "s3://bkt/tw/tn_1/g" || o.Cluster.Endpoint != dc.proxy.Endpoint() || o.Cluster.AccessKeyID == "k" || o.Cluster.SecretAccessKey == "s" {
		t.Fatalf("cluster config %+v: want the proxy and its own credentials", o.Cluster)
	}
	if r := w.doReplication(); r == nil || r.State != DOReplicated || r.Detail != "s3://bkt/tw/tn_1/g/" {
		t.Fatalf("state %+v", r)
	}
	// The microVM tier stays local and says so.
	if dc, w, _ := setup(b, doApp(t, true), bundle.TierMicroVM, empty); dc != nil || w.doReplication().State != DOLocal {
		t.Fatal("microVM tier replicated")
	}
	// Objects from before cluster mode: stays local, says why.
	pre := t.TempDir()
	os.MkdirAll(filepath.Join(pre, "tw-g-Counter"), 0o700)
	os.WriteFile(filepath.Join(pre, "tw-g-Counter", "abc.sqlite"), nil, 0o600)
	dc, w, o = setup(b, doApp(t, true), bundle.TierProcess, pre)
	if dc != nil || o.Cluster != nil {
		t.Fatal("pre-cluster objects replicated")
	}
	if r := w.doReplication(); r.State != DOLocal || !strings.Contains(r.Detail, "from before replication") {
		t.Fatalf("pre-cluster state %+v", r)
	}
	// The same directory once cluster mode claimed it (workerd's marker),
	// or holding only the alarm index: replicated.
	os.WriteFile(filepath.Join(pre, "tw-g-Counter", ".cluster"), nil, 0o600)
	if dc, _, _ := setup(b, doApp(t, true), bundle.TierProcess, pre); dc == nil {
		t.Fatal("a claimed directory is refused")
	}
	meta := t.TempDir()
	os.MkdirAll(filepath.Join(meta, "ns"), 0o700)
	os.WriteFile(filepath.Join(meta, "ns", "metadata.sqlite"), nil, 0o600)
	if preClusterObjects(meta) != "" {
		t.Fatal("metadata.sqlite alone counts as objects")
	}
}

func TestClusterExitLine(t *testing.T) {
	for _, tc := range []struct{ log, want string }{
		{"workerd/server/x.c++:1: info: up\n*** Fatal uncaught kj::Exception: leaving the cluster: its lease cannot be kept: renewal timed out\n", "leaving the cluster: its lease cannot be kept: renewal timed out"},
		{"some error\ncluster: catalog: request timed out", "cluster: catalog: request timed out"},
		{"Segmentation fault", ""},
	} {
		if got := clusterExitLine(tc.log); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.log, got, tc.want)
		}
	}
}
