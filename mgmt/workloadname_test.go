package mgmt

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// Stable workload node names (issue #714, workloadname.go).

// wnRegister registers host h1, with the rename feature or without it.
func wnRegister(t *testing.T, e *testEnv, renames bool) {
	t.Helper()
	r := RegisterRequest{HostID: "h1", CapacityNodes: 100, Tiers: []string{"process"}}
	if renames {
		r.Features = []string{features.WorkloadNodeName}
	}
	if _, _, err := e.m.RegisterHost(context.Background(), r, "", ""); err != nil {
		t.Fatal(err)
	}
}

func wnObject(t *testing.T, e *testEnv, id string) Object {
	t.Helper()
	o, err := e.store.GetObject(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// TestWorkloadNodeStableName: the entry node is named after the workload,
// and keeps that name across a redeploy, an undeploy and deploy, and a
// purge and deploy.
func TestWorkloadNodeStableName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	wnRegister(t, e, true)
	tn := v1Tenant(t, e, "t.ts.net", nil)
	deploy := func() DeployResponse {
		t.Helper()
		time.Sleep(3 * time.Millisecond) // a distinct createdAt for "latest deployment"
		var dep DeployResponse
		c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "mcp", "bundle": publicBundle(t, tailnetOnlyTwJSONC)}, &dep)
		return dep
	}
	entry := func(dep DeployResponse) CreateObjectResponse {
		t.Helper()
		var r CreateObjectResponse
		h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn, "workload": "mcp", "namespace": WorkloadNamespace, "objectName": "mcp", "epoch": dep.Epoch}, &r)
		if r.Hostname != "mcp" {
			t.Fatalf("entry node hostname %q, want the workload name", r.Hostname)
		}
		if a := hostAssignment(t, e, "mcp"); a.WorkloadHostname != "mcp" {
			t.Fatalf("assignment workloadHostname %q", a.WorkloadHostname)
		}
		return r
	}
	ready := func(r CreateObjectResponse, dep DeployResponse, node string) {
		t.Helper()
		h1.ok("PATCH", "/v1/objects/"+r.ObjectID, map[string]any{"status": "ready", "epoch": dep.Epoch, "stableNodeID": node, "magicDNS": "tw-mcp.t.ts.net"}, nil)
	}
	// An object of a class keeps its ID-derived name (ADR-006).
	dep := deploy()
	wl := entry(dep)
	ready(wl, dep, "nWL1")
	var room CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn, "workload": "mcp", "namespace": "Room", "objectName": "lobby", "epoch": dep.Epoch}, &room)
	if room.Hostname != room.ObjectID {
		t.Fatalf("object hostname %q, want its ID %s", room.Hostname, room.ObjectID)
	}

	// Redeploy: the same node, the same name.
	dep = deploy()
	if o := wnObject(t, e, wl.ObjectID); !o.Live() || o.Hostname != "mcp" {
		t.Fatalf("entry after redeploy: %+v", o)
	}

	// Undeploy, deploy: the old device goes before the new node is named.
	c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	dep = deploy()
	if !slices.Contains(e.ts.devicesDeleted(), "nWL1") {
		t.Fatalf("old entry device not deleted before the redeploy: %v", e.ts.devicesDeleted())
	}
	wl2 := entry(dep)
	if wl2.ObjectID != wl.ObjectID {
		t.Fatalf("entry node after undeploy+deploy is %s, was %s", wl2.ObjectID, wl.ObjectID)
	}
	ready(wl2, dep, "nWL2")

	// Undeploy, purge (tw down --purge), deploy.
	c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	if _, err := e.m.Purge(ctx, tn); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.ts.devicesDeleted(), "nWL2") {
		t.Fatalf("purge left the entry device: %v", e.ts.devicesDeleted())
	}
	entry(deploy())
}

// TestWorkloadNodeNameFallbacks: an older host, a public workload and a
// reserved name keep the ID-derived name; a host that upgrades renames on
// the next deploy.
func TestWorkloadNodeNameFallbacks(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	wnRegister(t, e, false)
	tn := v1Tenant(t, e, "t.ts.net", map[string]any{"publicIngress": "allow"})
	deploy := func(workload, tw string) DeployResponse {
		t.Helper()
		time.Sleep(3 * time.Millisecond)
		var dep DeployResponse
		c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": workload, "bundle": publicBundle(t, tw)}, &dep)
		return dep
	}
	create := func(workload, ns string, dep DeployResponse) CreateObjectResponse {
		t.Helper()
		var r CreateObjectResponse
		h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn, "workload": workload, "namespace": ns, "objectName": workload, "epoch": dep.Epoch}, &r)
		return r
	}

	// A host without the feature: the ID-derived name, as before.
	dep := deploy("mcp", tailnetOnlyTwJSONC)
	old := create("mcp", WorkloadNamespace, dep)
	if old.Hostname != old.ObjectID {
		t.Fatalf("entry on an older host: %q, want %s", old.Hostname, old.ObjectID)
	}
	// The host upgrades; the next deploy renames the live entry node.
	wnRegister(t, e, true)
	deploy("mcp", tailnetOnlyTwJSONC)
	if o := wnObject(t, e, old.ObjectID); o.Hostname != "mcp" || !o.Live() {
		t.Fatalf("entry after the host upgraded and a redeploy: %+v", o)
	}
	if a := hostAssignment(t, e, "mcp"); a.WorkloadHostname != "mcp" {
		t.Fatalf("assignment workloadHostname %q", a.WorkloadHostname)
	}

	// Reserved names (tailworks' own nodes, bare or behind "tw-").
	for _, w := range []string{"mgmt", "tw-mgmt", "host-a", "tw-host-a"} {
		r := create(w, WorkloadNamespace, deploy(w, tailnetOnlyTwJSONC))
		if r.Hostname != r.ObjectID {
			t.Fatalf("reserved %s: entry hostname %q, want %s", w, r.Hostname, r.ObjectID)
		}
	}

	// A public workload: the public node has the workload's name, the
	// entry node its ID-derived one.
	dep = deploy("support", publicTwJSONC)
	ent := create("support", WorkloadNamespace, dep)
	pub := create("support", PublicNamespace, dep)
	if ent.Hostname != ent.ObjectID || pub.Hostname != "support" {
		t.Fatalf("public workload: entry %q, public %q", ent.Hostname, pub.Hostname)
	}
	if a := hostAssignment(t, e, "support"); a.WorkloadHostname != ent.ObjectID {
		t.Fatalf("assignment workloadHostname %q, want %s", a.WorkloadHostname, ent.ObjectID)
	}
	h1.ok("PATCH", "/v1/objects/"+pub.ObjectID, map[string]any{"status": "ready", "epoch": dep.Epoch, "stableNodeID": "nPUB", "magicDNS": "tw-support.t.ts.net"}, nil)

	// Public routes removed: the public node is killed and its device
	// deleted before the entry node takes the name.
	deploy("support", tailnetOnlyTwJSONC)
	if !slices.Contains(e.ts.devicesDeleted(), "nPUB") {
		t.Fatalf("public device not deleted: %v", e.ts.devicesDeleted())
	}
	if o := wnObject(t, e, ent.ObjectID); o.Hostname != "support" {
		t.Fatalf("entry after public routes removed: %q", o.Hostname)
	}
	// Declared again: the entry node goes back to its ID-derived name.
	deploy("support", publicTwJSONC)
	if o := wnObject(t, e, ent.ObjectID); o.Hostname != ent.ObjectID {
		t.Fatalf("entry after public routes added: %q", o.Hostname)
	}
}

func TestEntryReservedName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"mgmt": true, "tw-mgmt": true, "host": true, "host-a": true, "tw-host-a": true, "mcp": false, "mgmt-ui": false, "api": false} {
		if got := entryReservedName(name); got != want {
			t.Errorf("entryReservedName(%q) = %v, want %v", name, got, want)
		}
	}
}
