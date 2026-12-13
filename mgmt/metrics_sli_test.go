package mgmt

import (
	"context"
	"strings"
	"testing"
)

// TestPlatformMetrics (#901): a heartbeat, a refused heartbeat and the
// store statements behind them show on GET /metrics under tw.platform.*:
// the heartbeat histogram and its outcomes, the lease a heartbeat could
// not renew, store statement latency by verb and table, API errors by
// code, and the gauges read from this Mgmt (hosts by status, clock,
// replicas, device deletes, the audit outbox).
func TestPlatformMetrics(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	ctx := context.Background()
	h1 := e.asHost("h1")
	h1.fail("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}}, 404, "host_not_registered")
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	var hb HeartbeatResponse
	h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []map[string]any{{"namespace": "nobody/ns", "epoch": 1}}}, &hb)
	if len(hb.Revoke) != 1 || hb.Revoke[0] != "nobody/ns" {
		t.Fatalf("revoke %v, want the lease this host never held", hb.Revoke)
	}

	// The registry is per process and other tests' Mgmts share it, so the
	// exposition is checked for the series these requests made (counters
	// only grow) and for every metric's presence; the gauges bound to a
	// Mgmt are read from this one directly.
	var b strings.Builder
	if err := Metrics().WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		`tw_platform_heartbeats_total{tw_heartbeat_outcome="ok"} `,
		`tw_platform_heartbeat_duration_seconds_count `,
		`tw_platform_lease_renew_failures_total `,
		`tw_platform_store_op_duration_seconds_count{tw_store_op="update",tw_store_table="hosts"} `,
		`tw_platform_store_op_duration_seconds_count{tw_store_op="select",tw_store_table="hosts"} `,
		`tw_platform_store_op_duration_seconds_count{tw_store_op="update",tw_store_table="leases"} `,
		`tw_platform_store_op_duration_seconds_count{tw_store_op="commit"} `,
		`tw_platform_api_errors_total{http_response_status_code="404",tw_error_code="host_not_registered"} `,
		`tw_platform_audit_appended_total `,
		"# TYPE tw_platform_store_errors_total counter",
		"# TYPE tw_platform_audit_drain_failures_total counter",
		"# TYPE tw_platform_reaper_kills_total counter",
		"# TYPE tw_platform_mint_unknown_total counter",
		"# TYPE tw_platform_hosts gauge",
		"# TYPE tw_platform_objects gauge",
		"# TYPE tw_platform_audit_outbox gauge",
		"# TYPE tw_platform_device_deletes_pending gauge",
		"# TYPE tw_platform_clock_offset_seconds gauge",
		"# TYPE tw_platform_clock_sync_age_seconds gauge",
		"# TYPE tw_platform_clock_ok gauge",
		"# TYPE tw_platform_replicas_live gauge",
		"# TYPE tw_platform_replicas_ok gauge",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `tw_store_table=""`) || strings.Contains(body, "tw_store_op=\"other\"") {
		t.Fatalf("store labels must drop an empty table and name every verb:\n%s", body)
	}

	// The gauges, from this Mgmt: one live host; a local (SQLite) clock
	// that is always in agreement; this replica alone; nothing to delete.
	n, err := e.m.hostsByStatus(ctx)
	if err != nil || n["live"] != 1 || n["stale"] != 0 || n["pending"] != 0 {
		t.Fatalf("hosts by status %v, %v; want one live host", n, err)
	}
	if cs := e.m.clockStatus(); !cs.OK || cs.OffsetMs != 0 {
		t.Fatalf("clock %+v", cs)
	}
	if rs := e.m.replicaStatus(); !rs.OK || rs.Live != 1 {
		t.Fatalf("replicas %+v", rs)
	}
	if e.m.PendingDeletes() != 0 {
		t.Fatalf("pending deletes %d", e.m.PendingDeletes())
	}
	// Once attached, the registry reads them the same way.
	sli.attach(e.m)
	b.Reset()
	Metrics().WritePrometheus(&b)
	body = b.String()
	for _, want := range []string{
		`tw_platform_hosts{tw_host_status="live"} `,
		`tw_platform_hosts{tw_host_status="stale"} `,
		`tw_platform_hosts{tw_host_status="pending"} `,
		"\ntw_platform_clock_ok 1\n",
		"\ntw_platform_replicas_live ",
		"\ntw_platform_device_deletes_pending ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics lacks %q:\n%s", want, body)
		}
	}

	// A reaper tick publishes the live objects by status (dead ones are not
	// a series); a pass its kills.
	sli.observeLiveObjects(map[string]int{StatusReady: 2, StatusPending: 1, StatusKilled: 7})
	sli.reaperKilled("ttl_expired", 2)
	b.Reset()
	Metrics().WritePrometheus(&b)
	body = b.String()
	for _, want := range []string{
		`tw_platform_objects{tw_object_status="ready"} `,
		`tw_platform_objects{tw_object_status="pending"} `,
		`tw_platform_objects{tw_object_status="minted"} `, // a status with no objects reads 0, not nothing
		`tw_platform_reaper_kills_total{tw_kill_reason="ttl_expired"} `,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics lacks %q:\n%s", want, body)
		}
	}
}

// TestStoreOpOf: the statement labels are the verb and the table, bounded
// by the schema, whatever the statement's parameters.
func TestStoreOpOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ q, op, table string }{
		{"SELECT id FROM hosts WHERE id=$1", "select", "hosts"},
		{"\n\tSELECT COUNT(*) FROM objects WHERE root_id=? AND id<>?", "select", "objects"},
		{"SELECT d.id FROM deployments d\n WHERE NOT EXISTS (SELECT 1 FROM deployments x)", "select", "deployments"},
		{"SELECT COUNT(*) FROM (SELECT 1 FROM leases) AS t", "select", ""},
		{"SELECT (extract(epoch from clock_timestamp())*1000000)::bigint", "select", ""},
		{"SELECT pg_advisory_lock(7464)", "select", ""},
		{"INSERT INTO audit_outbox (id, created_at, record) VALUES (?, ?, ?)", "insert", "audit_outbox"},
		{"insert into leases (name) values (?) ON CONFLICT (name) DO NOTHING", "insert", "leases"},
		{"UPDATE leases SET expires_at=? WHERE name=? AND holder=?", "update", "leases"},
		{"DELETE FROM audit_outbox WHERE id=? RETURNING record", "delete", "audit_outbox"},
		{"CREATE TABLE IF NOT EXISTS hosts (id TEXT PRIMARY KEY)", "create", ""},
		{"PRAGMA foreign_keys=ON", "pragma", ""},
		{"WITH x AS (SELECT 1) SELECT * FROM x", "with", ""},
		{"", "other", ""},
		{"   ", "other", ""},
		{"(SELECT 1)", "other", ""},
	} {
		op, table := storeOpOf(tc.q)
		if op != tc.op || table != tc.table {
			t.Errorf("storeOpOf(%q) = %q, %q; want %q, %q", tc.q, op, table, tc.op, tc.table)
		}
	}
}
