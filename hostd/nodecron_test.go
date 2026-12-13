package hostd_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
)

// TestNodeCron (#973): a Node app's node.crons are path crons. A run is a
// GET to the path with a signed cron header the app verifies with getCron();
// a 2xx is "ok", anything else "exception"; a tailnet caller hitting the
// same path is not a cron run.
func TestNodeCron(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("short")
	}
	if _, err := os.Stat(hostdtest.NodeDeps()); err != nil {
		t.Skip("node tier deps not installed (make test-node)")
	}
	s := startSuite(t, fakemgmt.Config{})
	e := s.e
	dep := e.DeployNode(hostdtest.Fixture("nodeprobe"), "nodeprobe", nil)
	wl := e.WaitActive("nodeprobe", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	base := "http://" + wl.IP

	for _, w := range e.Host.Status().Workloads {
		if w.Workload == "nodeprobe" && !slices.Equal(w.Crons, []string{"0 0 1 1 *", "0 0 2 1 *"}) {
			t.Fatalf("status crons: %q", w.Crons)
		}
	}
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	res, err := e.Host.RunCron(context.Background(), e.TenantID, "nodeprobe", "0 0 1 1 *", at)
	if err != nil || res.Outcome != "ok" {
		t.Fatalf("RunCron ok path: %+v %v", res, err)
	}
	res, err = e.Host.RunCron(context.Background(), e.TenantID, "nodeprobe", "0 0 2 1 *", at)
	if err != nil || res.Outcome != "exception" || !strings.Contains(res.Error, "answered 500") {
		t.Fatalf("RunCron failing path: %+v %v", res, err)
	}
	if _, err := e.Host.RunCron(context.Background(), e.TenantID, "nodeprobe", "*/5 * * * *", at); err == nil {
		t.Fatal("RunCron ran a schedule the app doesn't declare")
	}
	// A tailnet caller on the cron path is not a cron run (netd strips any
	// x-tw-caller it sends).
	if code, _, b := s.do("GET", base+"/cron/tick", nil, "x-tw-caller", "v1.e30.AAAA"); code != 401 {
		t.Fatalf("tailnet GET /cron/tick: %d %s", code, b)
	}
	code, _, b := s.do("GET", base+"/cron/runs", nil)
	var got struct {
		Runs []struct {
			Schedule      string `json:"schedule"`
			Path          string `json:"path"`
			ScheduledTime int64  `json:"scheduledTime"`
			Method        string `json:"method"`
			UserAgent     string `json:"userAgent"`
		} `json:"runs"`
		Refused int `json:"refused"`
	}
	if code != 200 || json.Unmarshal(b, &got) != nil {
		t.Fatalf("/cron/runs: %d %s", code, b)
	}
	if len(got.Runs) != 2 || got.Refused != 1 {
		t.Fatalf("runs: %s", b)
	}
	r := got.Runs[0]
	if r.Schedule != "0 0 1 1 *" || r.Path != "/cron/tick" || r.ScheduledTime != at.UnixMilli() || r.Method != "GET" || r.UserAgent != hostd.NodeCronUserAgent {
		t.Fatalf("first run: %+v", r)
	}
	if got.Runs[1].Path != "/cron/tick?fail=1" {
		t.Fatalf("second run: %+v", got.Runs[1])
	}
}
