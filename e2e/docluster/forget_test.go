//go:build e2edocluster

package docluster

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestHostdForgetPurgesBucket (issue #840): forgetting a replicated
// workload makes its host delete its DO storage on disk and its keys in
// the bucket, and only its keys: another tenant prefix's object stays.
// A deploy of the name then starts with no objects.
func TestHostdForgetPurgesBucket(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "hostd-forget")
	e := newTwEnv(t, rf, "hostd-forget")
	e.startHost("h1", false)
	bundle := e.kvBundle()
	d, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("deploy: %d %s", st, b)
	}
	d = e.waitActive(d.DeploymentID, 90*time.Second)
	waitFor(t, e, 10*time.Second, "kv replicated on h1", func() bool { s, _, _ := e.kvState("h1"); return s == "replicated" })
	for i := 0; i < 5; i++ {
		k := fmt.Sprintf("k%d", i)
		waitFor(t, e, 30*time.Second, "put "+k, func() bool { return e.kvPut(d.Endpoint.MagicDNS, "o", k, "1") == nil })
	}
	bk := rf.client("hostd-forget")
	scope := "tw/" + e.tenant + "/kv/"
	if keys, _, err := bk.list(scope, 0); err != nil || len(keys) == 0 {
		t.Fatalf("nothing in the bucket under %s: %v %v", scope, keys, err)
	}
	// A neighbour that shares the workload's prefix as a string, not as a path.
	if resp, b, err := bk.do("PUT", "tw/"+e.tenant+"/kv-other/keep", nil, []byte("x"), nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("put neighbour: %v %s", err, b)
	}
	dir := filepath.Join(e.dir, "h1", "data", "tenants", e.tenant, "workloads", "kv")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("no workload dir: %v", err)
	}

	if st, b := e.do("DELETE", "/v1/deployments/"+d.DeploymentID, nil, nil); st/100 != 2 {
		t.Fatalf("undeploy: %d %s", st, b)
	}
	var res mgmt.WorkloadForgotten
	if st, b := e.do("DELETE", "/v1/tenants/"+e.tenant+"/workloads/kv", nil, &res); st != 200 {
		t.Fatalf("forget: %d %s", st, b)
	}
	start := time.Now()
	waitFor(t, e, 60*time.Second, "the bucket and the disk purged", func() bool {
		keys, _, err := bk.list(scope, 0)
		_, serr := os.Stat(dir)
		return err == nil && len(keys) == 0 && os.IsNotExist(serr)
	})
	t.Logf("forget: h1 purged kv from disk and bucket %.2fs after the forget", time.Since(start).Seconds())
	if keys, _, err := bk.list("tw/"+e.tenant+"/kv-other/", 0); err != nil || len(keys) != 1 {
		t.Fatalf("the neighbour's key: %v %v", keys, err)
	}

	// The name deploys fresh: the object starts with no keys.
	d2, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("deploy after the forget: %d %s", st, b)
	}
	d2 = e.waitActive(d2.DeploymentID, 90*time.Second)
	kv, _ := e.eventuallyDump(d2.Endpoint.MagicDNS, "o", 60*time.Second)
	if len(kv) != 0 {
		t.Fatalf("after the forget the object has %v", kv)
	}
}
