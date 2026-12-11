package mgmt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// hostRmEnv deploys the replicated stateful workload "w" and the stateless
// "web" on h1 (bucketA). h1 reports w's DO storage replicated.
func hostRmEnv(t *testing.T, others map[string][]string) *doFailoverEnv {
	t.Helper()
	hosts := map[string][]string{"h1": {bucketA}}
	for k, v := range others {
		hosts[k] = v
	}
	e := newDOFailoverEnv(t, hosts)
	d, err := e.deploy("h1", false, false)
	if err != nil {
		t.Fatal(err)
	}
	web := makeBundle(t, map[string]string{"tailworks.jsonc": `{ "tailnet": { "tags": ["tag:tw-web"] } }`, "dist/index.js": "export default {}"})
	if _, err := e.m.Deploy(context.Background(), DeployRequest{TenantID: e.tn.ID, Workload: "web", Host: "h1", Bundle: web}); err != nil {
		t.Fatal(err)
	}
	e.report("h1", d.DeploymentID, DOReplicated)
	for h := range others {
		e.report(h, "", "")
	}
	return e
}

// tw host rm --force moves a workload whose DO storage is replicated to a
// host on the same bucket, as tw host drain does, instead of killing it;
// the rest is removed as before.
func TestHostRmMovesReplicated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		silent bool // h1 stopped heartbeating, its leases expired
	}{
		{name: "live host"},
		{name: "silent host", silent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := hostRmEnv(t, map[string][]string{"h2": nil, "h3": {bucketA}})
			if tc.silent {
				e.clk.advance(NamespaceLeaseTTL + 5*time.Second)
				e.report("h2", "", "")
				e.report("h3", "", "")
			}
			res, err := e.m.DeleteHost(ctx, "h1", true, "test")
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Moved) != 1 || res.Moved[0].Workload != "w" || res.Moved[0].To != "h3" {
				t.Fatalf("moved %+v, want w to h3 (the host on h1's bucket)", res.Moved)
			}
			if l, err := e.st.GetLease(ctx, LeaseName(e.tn.ID, "w")); err != nil || l.Holder != "h3" {
				t.Fatalf("w's lease %+v %v, want held by h3", l, err)
			}
			if !slices.Contains(res.LeasesReleased, LeaseName(e.tn.ID, "web")) || slices.Contains(res.LeasesReleased, LeaseName(e.tn.ID, "w")) {
				t.Fatalf("leases released %v: want web's (killed as before), not w's (moved)", res.LeasesReleased)
			}
			nd, err := e.st.GetDeployment(ctx, res.Moved[0].DeploymentID)
			if err != nil || nd.HostID != "h3" || nd.StoppedAt != 0 {
				t.Fatalf("moved deployment %+v %v, want live on h3", nd, err)
			}
			if _, err := e.st.GetHost(ctx, "h1"); err == nil {
				t.Fatal("h1 should be removed")
			}
			recs, _ := e.st.ListAudit(ctx, AuditFilter{Kinds: []string{"host_delete"}})
			if len(recs) != 1 || !strings.Contains(string(recs[0].Detail), `"moved":1`) {
				t.Fatalf("host_delete audit should count the move: %+v", recs)
			}
		})
	}
}

// With no other host on the bucket, drain leaves a replicated workload on
// its host and reports it refused; host rm matches: it removes nothing and
// answers 409 host_workloads_unmoved.
func TestHostRmReplicatedNoEligibleHost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		others map[string][]string
	}{
		{name: "only another bucket", others: map[string][]string{"h2": {bucketB}}},
		{name: "no bucket", others: map[string][]string{"h2": nil}},
		{name: "no other host", others: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := hostRmEnv(t, tc.others)
			before, _ := e.m.HostLeases(ctx, "h1")
			_, err := e.m.DeleteHost(ctx, "h1", true, "test")
			var me *Error
			if !errors.As(err, &me) || me.Status != 409 || me.Code != "host_workloads_unmoved" {
				t.Fatalf("DeleteHost: %v, want 409 host_workloads_unmoved", err)
			}
			refused, _ := me.Missing["refused"].([]DrainRefusal)
			if len(refused) != 1 || refused[0].Workload != "w" {
				t.Fatalf("missing.refused %+v, want w", me.Missing)
			}
			h, err := e.st.GetHost(ctx, "h1")
			if err != nil {
				t.Fatalf("h1 must stay registered: %v", err)
			}
			if h.CordonedAt == 0 {
				t.Error("h1 stays cordoned, as after a drain")
			}
			after, _ := e.m.HostLeases(ctx, "h1")
			if len(after) != len(before) || len(after) != 2 {
				t.Fatalf("leases %v -> %v: nothing may be killed or released", before, after)
			}
			if recs, _ := e.st.ListAudit(ctx, AuditFilter{Kinds: []string{"host_delete"}}); len(recs) != 0 {
				t.Fatalf("no host_delete on a refusal: %+v", recs)
			}
		})
	}
}

// Without replicated storage, host rm --force is unchanged: everything is
// killed, nothing moves.
func TestHostRmLocalUnchanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": {bucketA}})
	d, err := e.deploy("h1", false, false)
	if err != nil {
		t.Fatal(err)
	}
	e.report("h1", d.DeploymentID, DOLocal)
	e.report("h2", "", "")
	res, err := e.m.DeleteHost(ctx, "h1", true, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 0 || len(res.LeasesReleased) != 1 {
		t.Fatalf("local DO storage: %+v, want released, not moved", res)
	}
}
