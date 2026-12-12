//go:build e2eplacement

package placement

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// forgetPurgesEveryHost (issue #840): the workload ran on h1 and h2 (it
// moved); after an undeploy, forgetting it makes both hosts delete its
// workload dir (DO storage included) at their next heartbeats and report
// it, its D1 store is deleted, and the name deploys again on a fresh entry
// node.
func forgetPurgesEveryHost(t *testing.T, e *env, st *mgmt.SQLStore, tenantID, workload, depID string, deploy func(map[string]any) deployment) {
	t.Helper()
	dirs := map[string]string{}
	for _, h := range []string{"h1", "h2"} {
		dirs[h] = filepath.Join(e.dir, h, "data", "tenants", tenantID, "workloads", workload)
		if _, err := os.Stat(dirs[h]); err != nil {
			t.Fatalf("%s has no dir for %s before the forget: %v", h, workload, err)
		}
	}
	e.must("DELETE", "/v1/deployments/"+depID, nil, nil)
	var res mgmt.WorkloadForgotten
	e.must("DELETE", "/v1/tenants/"+tenantID+"/workloads/"+workload+"?reason=e2e", nil, &res)
	if len(res.Hosts) != 2 || res.Deployments < 3 || res.Stores < 1 {
		t.Fatalf("forget: %+v", res)
	}
	// Its D1 store went with it (#840: only the audit stays).
	if sts, err := st.ListStores(context.Background(), tenantID, workload, "", mgmt.Page{}); err != nil || len(sts) != 0 {
		t.Fatalf("stores left after the forget: %+v %v", sts, err)
	}
	start := time.Now()
	for i := 0; ; i++ {
		left := 0
		for _, d := range dirs {
			if _, err := os.Stat(d); err == nil {
				left++
			}
		}
		pending, err := st.PendingWorkloadPurges(context.Background(), tenantID, workload)
		if err != nil {
			t.Fatal(err)
		}
		if left == 0 && len(pending) == 0 {
			break
		}
		if i > 300 {
			e.dumpLogs()
			t.Fatalf("after the forget: %d workload dirs left, purges pending on %v", left, pending)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("FORGET: both hosts purged %s %.2fs after the forget", workload, time.Since(start).Seconds())
	d := deploy(map[string]any{"host": "h2"})
	if d.Host != "h2" || d.Endpoint.Status == mgmt.StatusKilled {
		t.Fatalf("deploy after the forget: %+v", d)
	}
}
