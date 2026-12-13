package mgmt

import (
	"context"
	"strings"
	"testing"
)

// TestPlatformEventMetrics (#903): the two platform events that had no
// metric. A chain's verification verdict shows as
// tw_platform_audit_chain_ok per chain: 1 once a chain verifies, 0 once a
// record on it fails to (here a host record whose hash doesn't match its
// body, as a tampered store would show). Hosts outside the version window
// count in tw_platform_hosts_skewed, as GET /v1/status lists them.
func TestPlatformEventMetrics(t *testing.T) {
	t.Parallel()
	e := newVersionedEnv(t, "0.3.0")
	ctx := context.Background()

	// A host one line behind registers. One two lines behind is refused at
	// registration, but a host that registered before mgmt moved on is
	// still in the table: written straight to the store, as that history
	// leaves it.
	e.asHost("h1").ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "version": "0.2.4", "os": "linux",
		"protocols": map[string]int{"push": 1}, "features": []string{"kv"}}, nil)
	if n, err := e.m.hostsSkewed(ctx); err != nil || n != 0 {
		t.Fatalf("hosts skewed %d, %v; want 0 with h1 at 0.2.4 against mgmt 0.3.0", n, err)
	}
	if err := e.m.store.UpsertHost(ctx, Host{ID: "old", CapacityNodes: 10, Tiers: []string{"process"}, Version: "0.1.0", LastSeen: e.m.now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.m.hostsSkewed(ctx); err != nil || n != 1 {
		t.Fatalf("hosts skewed %d, %v; want 1 (old at 0.1.0 is two lines behind 0.3.0)", n, err)
	}

	// The mgmt chain verifies. A host chain carrying a record whose hash
	// isn't its body's doesn't, from that record on. The chain name is this
	// test's own: the registry is per process and other tests verify too.
	if st := e.m.VerifyChain(ctx, "mgmt"); !st.OK {
		t.Fatalf("mgmt chain: %+v", st)
	}
	const bad = "host:events-tampered"
	if _, err := e.m.store.AppendAudit(ctx, AuditRecord{Chain: bad, TS: "2026-01-01T00:00:00Z", Kind: "kill", Hash: "not-the-body-hash", Raw: []byte(`{"kind":"kill"}`)}); err != nil {
		t.Fatal(err)
	}
	if st := e.m.VerifyChain(ctx, bad); st.OK || st.BrokenAt != 1 {
		t.Fatalf("tampered chain: %+v (want broken at 1)", st)
	}

	// On /metrics: the verdict per chain, the skewed gauge registered (its
	// value is whichever Mgmt is attached, so only the type is checked).
	sli.attach(e.m)
	var b strings.Builder
	if err := Metrics().WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		"# TYPE tw_platform_hosts_skewed gauge",
		"# TYPE tw_platform_audit_chain_ok gauge",
		`tw_platform_audit_chain_ok{tw_audit_chain="mgmt"} `,
		"\ntw_platform_audit_chain_ok{tw_audit_chain=\"" + bad + "\"} 0\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics lacks %q:\n%s", want, body)
		}
	}
}
