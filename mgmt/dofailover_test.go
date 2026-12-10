package mgmt

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// doFailoverEnv is mgmt with tenant tn and hosts registered with the given
// features, on a stepped store clock.
type doFailoverEnv struct {
	t   *testing.T
	m   *Mgmt
	st  *SQLStore
	clk *stepClock
	tn  Tenant
}

const (
	bucketA = "do-bucket:aaaaaaaaaaaaaaaa"
	bucketB = "do-bucket:bbbbbbbbbbbbbbbb"
	// statefulJSONC has a Durable Object class (fenced).
	statefulJSONC = `{ "tailnet": { "objects": { "Room": { "tags": ["tag:tw-room"] } } } }`
)

func newDOFailoverEnv(t *testing.T, hosts map[string][]string) *doFailoverEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := OpenStore(ctx, filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	clk := &stepClock{now: time.Unix(1_800_000_000, 0)}
	st.SetClock(clk)
	cust, _ := OpenFileCustody(filepath.Join(dir, "c"))
	m, err := New(Config{Store: st, Custody: cust, Broker: &Broker{}, IDSecret: []byte("0123456789abcdef"), ReapInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	kf := filepath.Join(dir, "api.env")
	writeTestOAuthFile(t, kf)
	tn, err := m.CreateTenant(ctx, TenantRequest{Tailnet: "t.ts.net", MintMode: MintOAuth, OAuthClientFile: kf})
	if err != nil {
		t.Fatal(err)
	}
	for id, fs := range hosts {
		if _, _, err := m.RegisterHost(ctx, RegisterRequest{HostID: id, CapacityNodes: 10, Tiers: []string{"process"}, Features: fs}, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	return &doFailoverEnv{t: t, m: m, st: st, clk: clk, tn: tn}
}

func (e *doFailoverEnv) bundle() []byte {
	return makeBundle(e.t, map[string]string{"tailworks.jsonc": statefulJSONC, "dist/index.js": "export default {}"})
}

// deploy deploys the stateful workload "w".
func (e *doFailoverEnv) deploy(host string, replace, force bool) (DeployResponse, error) {
	return e.m.Deploy(context.Background(), DeployRequest{TenantID: e.tn.ID, Workload: "w", Host: host, Replace: replace, ForceTakeover: force, Bundle: e.bundle()})
}

// report has host heartbeat, reporting deployment dep's DO replication
// (state "" = no report).
func (e *doFailoverEnv) report(host, dep, state string) {
	e.t.Helper()
	var ds []DeploymentStatus
	if dep != "" {
		s := DeploymentStatus{DeploymentID: dep, Status: "active"}
		if state != "" {
			s.DOReplication = &DOReplication{State: state}
		}
		ds = append(ds, s)
	}
	if _, err := e.m.Heartbeat(context.Background(), host, 0, nil, ds...); err != nil {
		e.t.Fatal(err)
	}
}

func doErrCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// A stateful workload whose DO storage is replicated moves off a silent
// host without --force-takeover, but only to a host on the same bucket;
// one that isn't replicated keeps ADR-028's guard.
func TestDOReplicatedTakeover(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		state   string              // h1's report for the deployment
		hosts   map[string][]string // besides h1 (bucketA)
		want    string              // host, or error code
		replica bool                // audit says doReplicated
	}{
		{name: "replicated, same bucket", state: DOReplicated, hosts: map[string][]string{"h2": {bucketA}}, want: "h2", replica: true},
		{name: "bucket unreachable: acked writes are in the bucket", state: DOBucketUnreachable, hosts: map[string][]string{"h2": {bucketA}}, want: "h2", replica: true},
		{name: "replicated, only another bucket", state: DOReplicated, hosts: map[string][]string{"h2": {bucketB}}, want: "no_host"},
		{name: "replicated, no bucket", state: DOReplicated, hosts: map[string][]string{"h2": nil}, want: "no_host"},
		{name: "replicated: placement picks the host with the bucket", state: DOReplicated, hosts: map[string][]string{"h2": nil, "h3": {bucketA}, "h4": {bucketB}}, want: "h3", replica: true},
		{name: "local", state: DOLocal, hosts: map[string][]string{"h2": {bucketA}}, want: "takeover_unconfirmed"},
		{name: "no report yet", state: "", hosts: map[string][]string{"h2": {bucketA}}, want: "takeover_unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts := map[string][]string{"h1": {bucketA}}
			for k, v := range tc.hosts {
				hosts[k] = v
			}
			e := newDOFailoverEnv(t, hosts)
			d, err := e.deploy("h1", false, false)
			if err != nil {
				t.Fatal(err)
			}
			e.report("h1", d.DeploymentID, tc.state)
			e.clk.advance(NamespaceLeaseTTL + 5*time.Second) // h1 silent past its lease and fence
			for h := range tc.hosts {
				e.report(h, "", "")
			}
			r, err := e.deploy("", false, false)
			got := r.Host
			if err != nil {
				got = doErrCode(err)
			}
			if got != tc.want {
				t.Fatalf("deploy: %+v %v, want %s", r, err, tc.want)
			}
			if tc.want == "no_host" && !strings.Contains(err.Error(), "-do-bucket") {
				t.Errorf("no_host should say why (the bucket): %v", err)
			}
			if err != nil {
				return
			}
			recs, _ := e.st.ListAudit(context.Background(), AuditFilter{TenantID: e.tn.ID, Kinds: []string{"deploy"}})
			found := false
			for _, a := range recs {
				d := string(a.Detail)
				if strings.Contains(d, `"takeoverFrom":"h1"`) && strings.Contains(d, `"forced":false`) && strings.Contains(d, `"doReplicated":true`) {
					found = true
				}
			}
			if found != tc.replica {
				t.Errorf("audit: takeover from h1 recorded as doReplicated = %v, want %v", found, tc.replica)
			}
		})
	}

	// --force-takeover still moves anywhere (accepting empty storage).
	e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": nil})
	d, _ := e.deploy("h1", false, false)
	e.report("h1", d.DeploymentID, DOReplicated)
	e.clk.advance(NamespaceLeaseTTL + 5*time.Second)
	e.report("h2", "", "")
	if r, err := e.deploy("", false, true); err != nil || r.Host != "h2" {
		t.Fatalf("forced takeover to a host without the bucket: %+v %v", r, err)
	}
}

// --replace off a live host and a drain move a replicated workload without
// confirming state loss; a local one still needs it.
func TestDOReplicatedReplaceAndDrain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, state := range []string{DOReplicated, DOLocal} {
		t.Run(state, func(t *testing.T) {
			e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": {bucketA}})
			d, err := e.deploy("h1", false, false)
			if err != nil {
				t.Fatal(err)
			}
			e.report("h1", d.DeploymentID, state)
			e.report("h2", "", "")
			_, err = e.deploy("h2", true, false)
			if state == DOLocal {
				if doErrCode(err) != "move_unconfirmed" {
					t.Fatalf("--replace of a local workload: %v, want move_unconfirmed", err)
				}
			} else if err != nil {
				t.Fatalf("--replace of a replicated workload: %v", err)
			}

			e2 := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": {bucketA}})
			d, _ = e2.deploy("h1", false, false)
			e2.report("h1", d.DeploymentID, state)
			e2.report("h2", "", "")
			res, err := e2.m.DrainHost(ctx, "h1", DrainOptions{}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if state == DOLocal {
				if len(res.Refused) != 1 || res.Refused[0].Code != "move_unconfirmed" {
					t.Fatalf("drain of a local workload: %+v", res)
				}
				return
			}
			if len(res.Moved) != 1 || res.Moved[0].To != "h2" {
				t.Fatalf("drain of a replicated workload: %+v", res)
			}
		})
	}
}

// The failover pass moves a replicated stateful workload off a silent host
// once its lease has expired, and leaves everything else alone.
func TestDOFailoverOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": {bucketA}})
	d, err := e.deploy("h1", false, false)
	if err != nil {
		t.Fatal(err)
	}
	e.report("h1", d.DeploymentID, DOReplicated)
	retry := map[string]time.Time{}

	// h1 live: nothing moves.
	if mv := e.m.doFailoverOnce(ctx, retry); len(mv) != 0 {
		t.Fatalf("moved off a live host: %+v", mv)
	}
	// h1 silent, its lease not yet expired (it may still be serving).
	e.clk.advance(HostLeaseTTL + time.Second)
	e.report("h2", "", "")
	if mv := e.m.doFailoverOnce(ctx, retry); len(mv) != 0 {
		t.Fatalf("moved before the lease expired: %+v", mv)
	}
	// Past the lease: it moves to h2.
	e.clk.advance(NamespaceLeaseTTL)
	e.report("h2", "", "")
	mv := e.m.doFailoverOnce(ctx, retry)
	if len(mv) != 1 || mv[0].To != "h2" || mv[0].Workload != "w" {
		t.Fatalf("failover: %+v, want w to h2", mv)
	}
	nd, err := e.st.GetDeployment(ctx, mv[0].DeploymentID)
	od, _ := e.st.GetDeployment(ctx, d.DeploymentID)
	if err != nil || len(nd.Bundle) == 0 || string(nd.Bundle) != string(od.Bundle) {
		t.Fatalf("the failover deployment must carry the workload's bundle (got %d bytes, %v)", len(nd.Bundle), err)
	}
	l, _ := e.st.GetLease(ctx, LeaseName(e.tn.ID, "w"))
	if l.Holder != "h2" {
		t.Fatalf("lease holder %q after failover, want h2", l.Holder)
	}
	recs, _ := e.st.ListAudit(ctx, AuditFilter{TenantID: e.tn.ID, Kinds: []string{"deploy"}})
	found := false
	for _, a := range recs {
		if a.ActingFor == doFailoverBy && strings.Contains(string(a.Detail), `"takeoverFrom":"h1"`) {
			found = true
		}
	}
	if !found {
		t.Error("the failover deploy must be audited as tw-failover with takeoverFrom")
	}
	// Once moved, a second pass (another replica, say) does nothing.
	if mv := e.m.doFailoverOnce(ctx, retry); len(mv) != 0 {
		t.Fatalf("moved twice: %+v", mv)
	}
}

func TestDOFailoverLeavesOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		state string
		h2    []string
		retry bool // a failed try waits doFailoverRetry
	}{
		{name: "local DO storage", state: DOLocal, h2: []string{bucketA}},
		{name: "no report", state: "", h2: []string{bucketA}},
		{name: "no host with the bucket", state: DOReplicated, h2: []string{bucketB}, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": tc.h2})
			d, err := e.deploy("h1", false, false)
			if err != nil {
				t.Fatal(err)
			}
			e.report("h1", d.DeploymentID, tc.state)
			e.clk.advance(NamespaceLeaseTTL + 5*time.Second)
			e.report("h2", "", "")
			retry := map[string]time.Time{}
			if mv := e.m.doFailoverOnce(ctx, retry); len(mv) != 0 {
				t.Fatalf("moved: %+v", mv)
			}
			if l, _ := e.st.GetLease(ctx, LeaseName(e.tn.ID, "w")); l.Holder != "h1" {
				t.Fatalf("lease moved to %q", l.Holder)
			}
			if _, ok := retry[LeaseName(e.tn.ID, "w")]; ok != tc.retry {
				t.Fatalf("retry recorded = %v, want %v", ok, tc.retry)
			}
		})
	}

	// A stateless workload on a silent host is not the failover's to move.
	e := newDOFailoverEnv(t, map[string][]string{"h1": {bucketA}, "h2": {bucketA}})
	b := makeBundle(t, map[string]string{"tailworks.jsonc": `{ "tailnet": { "tags": ["tag:tw-web"] } }`, "dist/index.js": "export default {}"})
	d, err := e.m.Deploy(ctx, DeployRequest{TenantID: e.tn.ID, Workload: "web", Host: "h1", Bundle: b})
	if err != nil {
		t.Fatal(err)
	}
	e.report("h1", d.DeploymentID, DOReplicated)
	e.clk.advance(NamespaceLeaseTTL + 5*time.Second)
	e.report("h2", "", "")
	if mv := e.m.doFailoverOnce(ctx, map[string]time.Time{}); len(mv) != 0 {
		t.Fatalf("moved a stateless workload: %+v", mv)
	}
}
