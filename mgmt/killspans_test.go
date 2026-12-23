package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKillPushTimeoutDefault(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ push, kill, want time.Duration }{
		{0, 0, defaultKillPushTimeout},
		{time.Second, 0, defaultKillPushTimeout},
		{10 * time.Second, 0, 10 * time.Second}, // never below PushTimeout
		{0, 3 * time.Second, 3 * time.Second},
	} {
		e := newTestEnvWith(t, func(c *Config) { c.PushTimeout, c.KillPushTimeout = tc.push, tc.kill })
		if got := e.m.cfg.KillPushTimeout; got != tc.want {
			t.Errorf("PushTimeout %v KillPushTimeout %v: got %v, want %v", tc.push, tc.kill, got, tc.want)
		}
	}
}

// killSlowSeq keeps killSlowHost's socket names apart across parallel tests.
var killSlowSeq atomic.Int64

// TestKillPushOutlastsPushTimeout (#1067): hostd answers a kill push only
// after workerd's in-process kill (#94), which can outlast PushTimeout on a
// loaded host. The kill push has its own, longer bound, so such a kill is
// still reported pushed, and the "kill spans" line says where the time went.
func TestKillPushOutlastsPushTimeout(t *testing.T) {
	t.Parallel()
	// The host's kill answer takes longer than PushTimeout: this gap is the
	// behaviour under test. KillPushTimeout stays generous for a loaded runner.
	const pushTimeout, hostDelay = 200 * time.Millisecond, 600 * time.Millisecond
	e := newTestEnvWith(t, func(c *Config) { c.PushTimeout, c.KillPushTimeout = pushTimeout, 30*time.Second })
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("tw-kill-%s-%d.sock", filepath.Base(e.sock), killSlowSeq.Add(1)))
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	kills := map[string]int{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/push/kill" {
			var k struct{ ObjectID string }
			json.NewDecoder(r.Body).Decode(&k)
			time.Sleep(hostDelay) // the in-process kill on a loaded host
			mu.Lock()
			kills[k.ObjectID]++
			mu.Unlock()
		}
		w.Write([]byte(`{"ok":true}`))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); os.Remove(sock) })
	if _, _, err := e.m.RegisterHost(context.Background(), RegisterRequest{HostID: "h1", CapacityNodes: 100, Tiers: []string{"process"}, PushURL: "unix://" + sock}, "", ""); err != nil {
		t.Fatal(err)
	}

	// A plain push is still bounded by PushTimeout.
	if err := e.m.push("h1", "/v1/push/kill", map[string]any{"objectID": "x"}); err == nil {
		t.Fatalf("a push slower than PushTimeout (%v) succeeded", pushTimeout)
	}

	c, h1 := e.c, e.asHost("h1")
	tn := v1Tenant(t, e, "t.ts.net", nil)
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "support", "bundle": publicBundle(t, tailnetOnlyTwJSONC)}, nil)
	var obj CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn, "namespace": "Room", "objectName": "alice"}, &obj)

	res, err := e.m.Kill(context.Background(), obj.ObjectID, KillRequest{Reason: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Killed, obj.ObjectID) || !slices.Contains(res.Pushed, obj.ObjectID) {
		t.Fatalf("kill: killed %v pushed %v errors %v; want %s killed and pushed", res.Killed, res.Pushed, res.Errors, obj.ObjectID)
	}
	mu.Lock()
	if n := kills[obj.ObjectID]; n != 1 {
		t.Fatalf("host answered %d kill pushes for %s, want 1", n, obj.ObjectID)
	}
	mu.Unlock()
	logs := e.logs.String()
	i := strings.Index(logs, `msg="kill spans" object=`+obj.ObjectID)
	if i < 0 {
		t.Fatalf("no kill spans line for %s:\n%s", obj.ObjectID, logs)
	}
	line, _, _ := strings.Cut(logs[i:], "\n")
	for _, k := range []string{"killed=1", "pushed=1", "errors=0", "load_ms=", "store_ms=", "push_ms=", "post_ms=", "total_ms="} {
		if !strings.Contains(line, k) {
			t.Errorf("kill spans line lacks %q: %s", k, line)
		}
	}
}
