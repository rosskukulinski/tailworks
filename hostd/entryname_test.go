package hostd_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
)

// Stable workload node names (issue #714, mgmt/workloadname.go,
// hostd/entryname.go).

func entryLabel(magicDNS string) string {
	l, _, _ := strings.Cut(magicDNS, ".")
	return l
}

// TestEntryNodeStableName: against the real mgmt, a workload's entry node
// is named after the workload, and keeps the bare name across a redeploy
// and an undeploy and deploy (never "<name>-1").
func TestEntryNodeStableName(t *testing.T) {
	s := startSuiteBackend(t, fakemgmt.Config{}, hostdtest.BackendReal)
	e := s.e
	ctx := context.Background()
	dep := e.Deploy(hostdtest.Template("mcp"), "mcp", nil)
	wl := e.WaitActive("mcp", dep, 60*time.Second)
	if wl.Hostname != "mcp" || entryLabel(wl.MagicDNS) != "mcp" {
		t.Fatalf("entry node %s (%s), want mcp", wl.Hostname, wl.MagicDNS)
	}
	dep = e.Deploy(hostdtest.Template("mcp"), "mcp", nil)
	if o := e.WaitActive("mcp", dep, 60*time.Second); o.ID != wl.ID || entryLabel(o.MagicDNS) != "mcp" {
		t.Fatalf("after a redeploy: %s %s, want %s mcp", o.ID, o.MagicDNS, wl.ID)
	}
	if err := e.Mgmt.Do(ctx, "DELETE", "/v1/deployments/"+dep, nil, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if o, ok := e.Host.Object(e.TenantID, "mcp", "", "mcp"); !ok || o.Status == "killed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("entry node not killed by the undeploy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	dep = e.Deploy(hostdtest.Template("mcp"), "mcp", nil)
	if o := e.WaitActive("mcp", dep, 60*time.Second); entryLabel(o.MagicDNS) != "mcp" {
		t.Fatalf("after undeploy and deploy: %s, want mcp", o.MagicDNS)
	}
}

// TestEntryNodeRename: an entry node whose assignment names it otherwise
// (one from before stable names, or a workload that added or removed
// public routes) is renamed in place at the next deploy, and mgmt gets the
// new MagicDNS name. (A name another device holds is not taken, and the
// node keeps its name; testcontrol doesn't de-duplicate names, so that path
// is not exercised here.)
func TestEntryNodeRename(t *testing.T) {
	s := startSuite(t, fakemgmt.Config{})
	e := s.e
	vars := map[string]string{"UPSTREAM": "http://ttest-echo/"}
	dep := e.Deploy(hostdtest.Template("hello"), "hello", vars)
	wl := e.WaitActive("hello", dep, 60*time.Second)

	waitName := func(want string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			o, _ := e.Host.Object(e.TenantID, "hello", "", "hello")
			fo, _ := e.FM.Object(o.ID)
			if o.ID == wl.ID && o.Hostname == want && entryLabel(o.MagicDNS) == want && entryLabel(fo.MagicDNS) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("entry node %s %s (mgmt %s), want %s", o.Hostname, o.MagicDNS, fo.MagicDNS, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	e.FM.SetWorkloadHostname("hello", "hello-new")
	dep = e.Deploy(hostdtest.Template("hello"), "hello", vars)
	e.WaitActive("hello", dep, 60*time.Second)
	waitName("hello-new")

}
