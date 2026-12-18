package mgmt

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// hostAuditSigner chains and signs records the way hostd does, for tests
// that POST /v1/audit as a host.
type hostAuditSigner struct {
	t    *testing.T
	key  ed25519.PrivateKey
	prev string
}

func newHostAuditSigner(t *testing.T) (*hostAuditSigner, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &hostAuditSigner{t: t, key: key}, base64.StdEncoding.EncodeToString(pub)
}

// record is the chain's next record: an allow about objectID ("" for
// none) with ts as given (any JSON value). It returns the record and its
// hash.
func (s *hostAuditSigner) record(ts any, objectID string) (map[string]any, string) {
	s.t.Helper()
	r := map[string]any{"ts": ts, "kind": "allow", "source": "host", "traceID": "tr-879", "prevHash": s.prev}
	if objectID != "" {
		r["objectID"] = objectID
	}
	b, _ := json.Marshal(r)
	h, err := HashRecord(b)
	if err != nil {
		s.t.Fatal(err)
	}
	r["hash"] = h
	r["hostSig"] = base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, []byte(h)))
	s.prev = h
	return r, h
}

// postAudit posts recs as host h and requires them accepted on a chain
// that verifies.
func postAudit(t *testing.T, h *apiClient, recs ...map[string]any) {
	t.Helper()
	batch := make([]any, 0, len(recs))
	for _, r := range recs {
		batch = append(batch, r)
	}
	var res struct {
		Accepted int
		Chain    ChainStatus
	}
	h.ok("POST", "/v1/audit", map[string]any{"records": batch}, &res)
	if res.Accepted != len(recs) || !res.Chain.OK {
		t.Fatalf("POST /v1/audit: accepted %d of %d, chain %+v", res.Accepted, len(recs), res.Chain)
	}
}

// auditByHash is one verified page of GET /v1/audit?query, by record hash.
func auditByHash(t *testing.T, c *apiClient, query string) map[string]AuditRecord {
	t.Helper()
	var page struct {
		Items    []AuditRecord `json:"items"`
		Verified bool          `json:"verified"`
	}
	c.ok("GET", "/v1/audit?limit=100&"+query, nil, &page)
	if !page.Verified {
		t.Fatalf("GET /v1/audit?%s: not verified", query)
	}
	out := map[string]AuditRecord{}
	for _, r := range page.Items {
		out[r.Hash] = r
	}
	return out
}

func wantIngest(t *testing.T, what string, r AuditRecord, want *AuditIngest) {
	t.Helper()
	switch {
	case want == nil && r.Ingest != nil:
		t.Errorf("%s: unexpected ingest note %+v", what, *r.Ingest)
	case want != nil && r.Ingest == nil:
		t.Errorf("%s: no ingest note, want %+v", what, *want)
	case want != nil && *r.Ingest != *want:
		t.Errorf("%s: ingest note %+v, want %+v", what, *r.Ingest, *want)
	}
}

// TestAPIAuditIngestStaleServedBy (issue #879, LEDGER H-audit-servedby): a
// host that lost a workload may still append records about its objects,
// and they are kept, chain-valid, but mgmt notes beside them that the host
// was no longer assigned the workload and who is. The host's trailing
// records right after a move, and the current host's records, carry no
// note. Decisions are on the store clock (SetClock), not the wall clock.
func TestAPIAuditIngestStaleServedBy(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	clk := &stepClock{now: time.Now()}
	e.store.SetClock(clk)
	c, h1, h2 := e.c, e.asHost("h1"), e.asHost("h2")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	s1, pub1 := newHostAuditSigner(t)
	s2, pub2 := newHostAuditSigner(t)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}, "auditPubKey": pub1}, nil)
	h2.ok("PUT", "/v1/hosts/h2", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}, "auditPubKey": pub2}, nil)
	bundle := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "dist/index.js": "export default {}"})
	var dep1 struct {
		DeploymentID string
		Epoch        int64
	}
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle, "host": "h1"}, &dep1)
	var root CreateObjectResponse
	h1.ok("POST", "/v1/objects", map[string]any{"tenantID": tn.TenantID, "workload": "support", "namespace": "SupportAgent", "objectName": "root", "epoch": dep1.Epoch}, &root)
	post := func(h *apiClient, s *hostAuditSigner) string {
		r, hash := s.record(clk.Now().UTC().Format(time.RFC3339Nano), root.ObjectID)
		postAudit(t, h, r)
		return hash
	}

	// h1 is assigned the workload: no note.
	current := post(h1, s1)
	// The workload moves to h2 (a second later: two deployments created
	// in the same store-clock millisecond would tie on created_at). h1's
	// trailing record arrives within AuditTSPast of the move: no note.
	clk.advance(time.Second)
	var dep2 struct {
		DeploymentID string
		Host         string
	}
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle, "host": "h2", "replace": true, "forceTakeover": true}, &dep2)
	if dep2.Host != "h2" {
		t.Fatalf("move went to %q, want h2", dep2.Host)
	}
	trailing := post(h1, s1)
	// Past the grace: h1's record is stale, h2 is assigned. h2's own
	// record is not.
	clk.advance(AuditTSPast + time.Second)
	stale := post(h1, s1)
	theirs := post(h2, s2)
	// Undeployed, and again past the grace: stale, nobody assigned. (The
	// killed object stays until the next deploy purges it.)
	c.ok("DELETE", "/v1/deployments/"+dep2.DeploymentID, nil, nil)
	clk.advance(AuditTSPast + time.Second)
	orphan := post(h1, s1)

	recs := auditByHash(t, c, "object="+root.ObjectID)
	for _, tc := range []struct {
		what, hash string
		want       *AuditIngest
	}{
		{"current host", current, nil},
		{"trailing record within the grace", trailing, nil},
		{"stale host, workload on h2", stale, &AuditIngest{ServedByStale: true, AssignedTo: "h2"}},
		{"the current host's record", theirs, nil},
		{"stale host, workload undeployed", orphan, &AuditIngest{ServedByStale: true}},
	} {
		r, ok := recs[tc.hash]
		if !ok {
			t.Errorf("%s: record %s was not kept", tc.what, tc.hash)
			continue
		}
		wantIngest(t, tc.what, r, tc.want)
	}
	// Kept means kept: both chains hold every record and verify, and the
	// note is outside the hashed body.
	var ver struct {
		OK     bool
		Chains []ChainStatus
	}
	c.ok("GET", "/v1/audit/verification", nil, &ver)
	if !ver.OK {
		t.Fatalf("verification: %+v", ver)
	}
	for _, want := range []struct {
		chain string
		n     int
	}{{"host:h1", 4}, {"host:h2", 1}} {
		found := false
		for _, cs := range ver.Chains {
			if cs.Chain == want.chain {
				found = true
				if cs.Records != want.n {
					t.Errorf("%s: %d records, want %d", want.chain, cs.Records, want.n)
				}
			}
		}
		if !found {
			t.Errorf("%s: no chain status in %+v", want.chain, ver.Chains)
		}
	}
}

// TestAPIAuditIngestClampsTS (issue #879): a host dates its own records.
// Within [now − AuditTSPast, now + AuditTSFuture] of the store clock the
// record is indexed at its own ts; outside, or when ts is not a time mgmt
// reads, it is indexed at the window's edge (the store clock, when invalid)
// and mgmt notes the host's value. raw keeps the record as signed either
// way. A ts that is not a date-time at all fails the spec's format, so the
// request validator refuses its batch before the handler (#970).
func TestAPIAuditIngestClampsTS(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	base := time.Now()
	clk := &stepClock{now: base}
	e.store.SetClock(clk)
	h1 := e.asHost("h1")
	s1, pub1 := newHostAuditSigner(t)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}, "auditPubKey": pub1}, nil)
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	// A leap second is a date-time to the spec (RFC 3339 allows second 60)
	// but not a time Go reads, so it passes the request validator and
	// reaches the handler's "invalid" clamp, the second layer.
	const leap = "2016-12-31T23:59:60Z"
	if _, err := time.Parse(time.RFC3339Nano, leap); err == nil {
		t.Fatalf("time.Parse(%q) succeeded: the invalid case needs a ts Go does not read", leap)
	}
	cases := []struct {
		name   string
		ts     any
		wantTS string
		want   *AuditIngest
	}{
		{"in the window", rfc(base.Add(-10 * time.Second)), rfc(base.Add(-10 * time.Second)), nil},
		{"at the past edge", rfc(base.Add(-AuditTSPast)), rfc(base.Add(-AuditTSPast)), nil},
		{"at the future edge", rfc(base.Add(AuditTSFuture)), rfc(base.Add(AuditTSFuture)), nil},
		{"far in the past", rfc(base.Add(-time.Hour)), rfc(base.Add(-AuditTSPast)), &AuditIngest{TSOriginal: rfc(base.Add(-time.Hour)), TSClamp: TSClampPast}},
		{"far in the future", rfc(base.Add(time.Hour)), rfc(base.Add(AuditTSFuture)), &AuditIngest{TSOriginal: rfc(base.Add(time.Hour)), TSClamp: TSClampFuture}},
		{"not a time mgmt reads", leap, rfc(base), &AuditIngest{TSOriginal: leap, TSClamp: TSClampInvalid}},
	}
	recs := make([]map[string]any, 0, len(cases))
	hashes := make([]string, len(cases))
	for i, tc := range cases {
		r, h := s1.record(tc.ts, "")
		recs = append(recs, r)
		hashes[i] = h
	}
	postAudit(t, h1, recs...)
	got := auditByHash(t, e.c, "chain=host:h1")
	for i, tc := range cases {
		r, ok := got[hashes[i]]
		if !ok {
			t.Errorf("%s: record was not kept", tc.name)
			continue
		}
		if r.TS != tc.wantTS {
			t.Errorf("%s: indexed ts %q, want %q", tc.name, r.TS, tc.wantTS)
		}
		wantIngest(t, tc.name, r, tc.want)
		var raw struct {
			TS any `json:"ts"`
		}
		if err := json.Unmarshal(r.Raw, &raw); err != nil || fmt.Sprint(raw.TS) != fmt.Sprint(tc.ts) {
			t.Errorf("%s: raw ts %v (%v), want the host's %v", tc.name, raw.TS, err, tc.ts)
		}
	}
	// The indexed ts is what since/until filter by: the hour-old record
	// is within the window now.
	since := auditByHash(t, e.c, "chain=host:h1&since="+rfc(base.Add(-AuditTSPast)))
	if _, ok := since[hashes[3]]; !ok {
		t.Errorf("the clamped record is not found by since=%s", rfc(base.Add(-AuditTSPast)))
	}
	// Not a date-time at all: the spec's format refuses the batch (400
	// bad_request naming the field, not the value) and nothing is stored.
	// Last, as the refused record still moved the signer's chain on.
	bad, badHash := s1.record("yesterday", "")
	st, eb := directSpec(t, e, "h1", "POST", "/v1/audit", map[string]any{"records": []any{bad}})
	if msg := fmt.Sprint(eb["message"]); st != 400 || eb["code"] != "bad_request" || !strings.Contains(msg, `"/records/0/ts"`) || strings.Contains(msg, "yesterday") {
		t.Fatalf("ts not a date-time: %d %v", st, eb)
	}
	if _, ok := auditByHash(t, e.c, "chain=host:h1")[badHash]; ok {
		t.Errorf("the refused record was stored")
	}
}

func TestAuditTSOriginal(t *testing.T) {
	t.Parallel()
	if got := auditTSOriginal(nil); got != "" {
		t.Errorf("nil: %q", got)
	}
	if got := auditTSOriginal("2026-11-11T00:00:00Z"); got != "2026-11-11T00:00:00Z" {
		t.Errorf("short: %q", got)
	}
	long := strings.Repeat("é", 100)
	got := auditTSOriginal(long)
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(long, strings.TrimSuffix(got, "…")) || len(got) > auditTSOriginalMax+len("…") {
		t.Errorf("long: %q (%d bytes)", got, len(got))
	}
}
