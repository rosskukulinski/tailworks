package hostd_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/sandbox/sandboxtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestContainerFenceInheritance (ADR-032 D2, ADR-028 §3): a container
// inherits its parent's fence. Partitioned from mgmt, the host stops a
// fenced workload's containers within FenceAfter (two live copies of one
// object's sandbox must not outlive the lease); a workload whose classes
// are all "fence": "never" keeps its containers, and they keep working.
func TestContainerFenceInheritance(t *testing.T) {
	t.Parallel()
	const fenceAfter = time.Second
	procs := &sandboxtest.Procs{}
	st, err := sandboxtest.ImageStore(t.TempDir(), []string{"sleep", "3600"}, "tw.test/box:1")
	if err != nil {
		t.Fatal(err)
	}
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}}, func(o *hostdtest.Options) {
		o.Containers, o.Images, o.FenceAfter, o.HeartbeatEvery = procs, st, fenceAfter, 100*time.Millisecond
	})
	e := s.e
	files, err := hostdtest.Build(hostdtest.Fixture("ctr"), nil)
	if err != nil {
		t.Fatal(err)
	}
	never := map[string][]byte{}
	for k, v := range files {
		never[k] = v
	}
	tj := string(files["tailworks.jsonc"])
	for _, c := range []string{`"Box": { "tags"`, `"PBox": { "tags"`, `"Plain": { "egress"`} {
		if !strings.Contains(tj, c) {
			t.Fatalf("fixture tailworks.jsonc changed: no %s", c)
		}
		tj = strings.Replace(tj, c, strings.Replace(c, "{ ", `{ "fence": "never", `, 1), 1)
	}
	never["tailworks.jsonc"] = []byte(tj)
	dF := e.DeployFiles(files, "fenced")
	dN := e.DeployFiles(never, "nofence")
	wF, wN := e.WaitActive("fenced", dF, 60*time.Second), e.WaitActive("nofence", dN, 60*time.Second)
	s.waitPeer(wF.IP)
	s.waitPeer(wN.IP)
	call := func(ip, path string, q ...string) map[string]any {
		t.Helper()
		v := url.Values{}
		for i := 0; i+1 < len(q); i += 2 {
			v.Set(q[i], q[i+1])
		}
		_, m := s.getJSON("http://" + ip + path + "?" + v.Encode())
		return m
	}
	ctrOf := func(wl string) hostd.ContainerStatus {
		for _, c := range e.Host.Containers() {
			if c.Workload == wl && c.Class == "Box" && c.Object == "a" {
				return c
			}
		}
		return hostd.ContainerStatus{}
	}
	// Before the partition, the stall fence (stallfence.go) can already
	// refuse the fenced workload's requests: a loaded runner that goes
	// FenceAfter without a successful heartbeat gets upstream_unavailable,
	// as designed, until the next heartbeat succeeds (#1079). A refused
	// request never reaches the object, so setup retries it. FenceAfter
	// stays 1 s, because what this test measures is the timing after the
	// partition.
	setup := func(ip, path string, q ...string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for n := 0; ; n++ {
			r := call(ip, path, q...)
			if r["code"] != "upstream_unavailable" || time.Now().After(deadline) {
				if n > 0 {
					t.Logf("setup %s %s: upstream_unavailable %d times before the partition (stall fence)", ip, path, n)
				}
				return r
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	for _, ip := range []string{wF.IP, wN.IP} {
		setup(ip, "/f/a/start")
		if r := setup(ip, "/f/a/exec", "argv", `["true"]`); r["exitCode"] != float64(0) {
			t.Fatalf("exec: %v", r)
		}
	}
	if ctrOf("fenced").State != "running" || ctrOf("nofence").State != "running" || procs.Live() != 2 {
		t.Fatalf("before: %+v %+v live %d", ctrOf("fenced"), ctrOf("nofence"), procs.Live())
	}

	e.FM.SetHeartbeatsDown(true)
	defer e.FM.SetHeartbeatsDown(false)
	// The fence stops a real (fake-runtime) process, so the timing here is
	// wall-clock and a loaded runner stretches it: unloaded it takes about
	// FenceAfter plus one heartbeat interval plus the kill, but it has been
	// seen at 3.5 s with other heavy jobs on the machine (#842). What this
	// test proves is that the fence fires and that the "fence": "never"
	// workload is spared, not how fast the kill lands, so the bound is
	// generous and the poll deadline sits above it. No lower bound either:
	// the fence counts from the last successful heartbeat, which a starved
	// heartbeat loop can leave well before the partition began.
	const fenceBound = fenceAfter + 10*time.Second
	t0 := time.Now()
	for ctrOf("fenced").State == "running" && time.Since(t0) < fenceBound+20*time.Second {
		time.Sleep(20 * time.Millisecond)
	}
	d := time.Since(t0)
	c := ctrOf("fenced")
	if c.State != "stopped" || !strings.Contains(c.ExitReason, "heartbeat lost") {
		t.Fatalf("fenced workload's container after %v: %+v", d, c)
	}
	if d > fenceBound {
		t.Fatalf("fenced container stopped %v after the partition (FenceAfter %v, bound %v)", d, fenceAfter, fenceBound)
	}
	t.Logf("fenced container stopped %v after the partition began (FenceAfter %v)", d.Round(time.Millisecond), fenceAfter)
	time.Sleep(3 * fenceAfter)
	if c := ctrOf("nofence"); c.State != "running" {
		t.Fatalf(`"fence": "never" workload's container was stopped: %+v`, c)
	}
	if procs.Live() != 1 {
		t.Fatalf("live fake containers %d, want 1 (the fence:never one)", procs.Live())
	}
	if r := call(wN.IP, "/f/a/exec", "argv", `["echo","still here"]`); r["stdout"] != "still here\n" {
		t.Fatalf("fence:never container unusable during the partition: %v", r)
	}
}
