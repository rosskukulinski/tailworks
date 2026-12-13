package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reapFixture is a store with a tenant for objects inserted directly (as
// TestMM_H09_ConcurrentKillOnce does), on a step clock, with replicas made
// on demand. Time moves with clk.advance, never by sleeping.
type reapFixture struct {
	t    *testing.T
	ctx  context.Context
	st   *SQLStore
	cust Custody
	clk  *stepClock
	tn   Tenant
	logs *lockedBuffer
}

func newReapFixture(t *testing.T) *reapFixture {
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
	cust, err := OpenFileCustody(filepath.Join(dir, "c"))
	if err != nil {
		t.Fatal(err)
	}
	f := &reapFixture{t: t, ctx: ctx, st: st, cust: cust, clk: clk, logs: &lockedBuffer{}}
	m := f.replica("rp_setup")
	kf := filepath.Join(dir, "api.env")
	writeTestOAuthFile(t, kf)
	if f.tn, err = m.CreateTenant(ctx, TenantRequest{Tailnet: "t.ts.net", MintMode: MintOAuth, OAuthClientFile: kf}); err != nil {
		t.Fatal(err)
	}
	return f
}

// replica is a Mgmt on the fixture's store, not started: the tests drive
// its ticks themselves (reapTick, Reap).
func (f *reapFixture) replica(id string) *Mgmt {
	f.t.Helper()
	m, err := New(Config{Store: f.st, Custody: f.cust, Broker: &Broker{}, IDSecret: []byte("0123456789abcdef"), ReplicaID: id,
		ReapInterval: 10 * time.Second, Log: slog.New(slog.NewTextHandler(f.logs, nil))})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(m.Close)
	return m
}

// object inserts a live object created at ms 1 (long ago on the fixture's
// clock): with a TTL it has expired; with a parent it is a sub-agent.
func (f *reapFixture) object(id, status string, ttl int64, parent string) {
	f.t.Helper()
	if err := f.st.CreateObject(f.ctx, Object{ID: id, TenantID: f.tn.ID, Workload: "w", Namespace: "A", Name: id, Hostname: id, RootID: id,
		ParentID: parent, Status: status, TTLSeconds: ttl, CreatedAt: 1}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *reapFixture) expired(id string) { f.object(id, StatusReady, 1, "") }

func (f *reapFixture) status(id string) string {
	o, err := f.st.GetObject(f.ctx, id)
	if err != nil {
		return err.Error()
	}
	return o.Status
}

// TestReaperLeaseOnePassPerTick (issue #899): three replicas share a store.
// Each tick every one of them tries the reaper lease, so one pass runs per
// tick however many replicas there are. The holder keeps the lease by
// taking it again; a holder that stops ticking loses it after
// reapLeaseTicks intervals and another replica takes over; one that closes
// hands it over at once.
func TestReaperLeaseOnePassPerTick(t *testing.T) {
	t.Parallel()
	f := newReapFixture(t)
	a, b, c := f.replica("rp_a"), f.replica("rp_b"), f.replica("rp_c")
	tick := func(ms ...*Mgmt) (ran []string) {
		for _, m := range ms {
			if m.reapTick(f.ctx) {
				ran = append(ran, m.replicaID)
			}
		}
		return ran
	}
	// Tick 1: every replica ticks; exactly one pass runs and it reaps.
	f.expired("o1")
	if ran := tick(a, b, c); len(ran) != 1 || ran[0] != "rp_a" {
		t.Fatalf("first tick: passes ran on %v, want rp_a only", ran)
	}
	if st := f.status("o1"); st != StatusKilled {
		t.Fatalf("o1 after the pass: %s", st)
	}
	// Tick 2: the holder renews; the others skip although they tick first.
	f.clk.advance(10 * time.Second)
	f.expired("o2")
	if ran := tick(b, c, a); len(ran) != 1 || ran[0] != "rp_a" {
		t.Fatalf("second tick: passes ran on %v, want the holder rp_a only", ran)
	}
	if st := f.status("o2"); st != StatusKilled {
		t.Fatalf("o2 after the pass: %s", st)
	}
	if st := a.reaperStatus(f.ctx); !st.Holder || !st.OK {
		t.Fatalf("holder's status: %+v", st)
	}
	if st := b.reaperStatus(f.ctx); st.Holder {
		t.Fatalf("a non-holder reports holder: %+v", st)
	}
	// The holder stops ticking. Within its lease nobody else reaps...
	f.clk.advance(25 * time.Second) // 25 s since rp_a last took it; the lease runs 30 s
	f.expired("o3")
	if ran := tick(b, c); len(ran) != 0 {
		t.Fatalf("passes ran on %v while the holder's lease was still live", ran)
	}
	if st := f.status("o3"); st != StatusReady {
		t.Fatalf("o3 reaped by a non-holder: %s", st)
	}
	// ...and once it has run out, the next tick takes over.
	f.clk.advance(6 * time.Second)
	if ran := tick(b, c); len(ran) != 1 || ran[0] != "rp_b" {
		t.Fatalf("after the holder's lease expired: passes ran on %v, want rp_b", ran)
	}
	if st := f.status("o3"); st != StatusKilled {
		t.Fatalf("o3 after the takeover: %s", st)
	}
	if ran := tick(a); len(ran) != 0 {
		t.Fatal("the old holder reaped after another replica took the lease")
	}
	// A clean shutdown of the holder hands the lease over at once.
	b.Close()
	f.expired("o4")
	if ran := tick(c); len(ran) != 1 {
		t.Fatal("after the holder closed, the next tick must take the lease without waiting for it to expire")
	}
	if st := f.status("o4"); st != StatusKilled {
		t.Fatalf("o4 after the handover: %s", st)
	}
}

// TestReaperKillCapHaltsMassReap (issue #902): a reap reason that applies
// to more live objects than ReapMaxKills in one pass is a bug until proven
// otherwise. The pass kills nothing for it, logs the refusal at Error with
// the count and the oldest objects, writes one reap_halted audit record for
// the episode and reports it in the status; the other reasons are still
// reaped; a normal expiry of a few objects is unaffected; raising the cap
// resumes it.
func TestReaperKillCapHaltsMassReap(t *testing.T) {
	t.Parallel()
	f := newReapFixture(t)
	m := f.replica("rp_a")
	ctx := f.ctx

	// A few expired objects: reaped as ever.
	for i := range 5 {
		f.expired(fmt.Sprintf("few%d", i))
	}
	if n, err := m.Reap(ctx); err != nil || n != 5 {
		t.Fatalf("five expired objects: reaped %d, %v", n, err)
	}
	if st := m.reaperStatus(ctx); !st.OK || len(st.Halted) != 0 {
		t.Fatalf("status after a normal pass: %+v", st)
	}

	// A bug-like pass: 1000 live objects "expired" at once.
	const flood = 1000
	for i := range flood {
		f.expired(fmt.Sprintf("bug%04d", i))
	}
	if n, err := m.Reap(ctx); err != nil || n != 0 {
		t.Fatalf("the flood pass must refuse: reaped %d, %v", n, err)
	}
	if live, _ := f.st.CountLive(ctx, f.tn.ID, ""); live != flood {
		t.Fatalf("%d live objects after the refused pass, want %d", live, flood)
	}
	logs := f.logs.String()
	for _, want := range []string{"level=ERROR", "reaper halted", "reason=ttl_expired", "candidates=1000", "maxKills=100", "bug0000", "bug0009", "-reap-max-kills"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the refusal log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "bug0010") {
		t.Errorf("the refusal log names more than the oldest ten objects:\n%s", logs)
	}
	recs, err := f.st.ListAudit(ctx, AuditFilter{Kinds: []string{"reap_halted"}})
	if err != nil || len(recs) != 1 {
		t.Fatalf("reap_halted records: %d, %v", len(recs), err)
	}
	var detail struct {
		Reason     string
		Candidates int
		MaxKills   int
		Objects    []string
		Fix        string
	}
	if err := json.Unmarshal(recs[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Reason != ReapTTLExpired || detail.Candidates != flood || detail.MaxKills != DefaultReapMaxKills || len(detail.Objects) != reapSampleIDs ||
		detail.Objects[0] != "bug0000" || detail.Fix != ReapHaltFix || recs[0].ActingFor != "tw-reaper" {
		t.Fatalf("reap_halted record: %s %+v", recs[0].Detail, recs[0])
	}
	st := m.reaperStatus(ctx)
	if st.OK || len(st.Halted) != 1 || st.Halted[0].Reason != ReapTTLExpired || st.Halted[0].Candidates != flood || len(st.Halted[0].Objects) != reapSampleIDs ||
		!strings.Contains(st.Message, "ttl_expired applies to 1000 live objects") {
		t.Fatalf("status while halted: %+v", st)
	}
	if sc, err := m.Status(ctx); err != nil || sc.Reaper.OK {
		t.Fatalf("GET /v1/status counters: %+v %v", sc.Reaper, err)
	}

	// The next pass stays halted and doesn't repeat the record; sub-agents
	// of a dead parent are still reaped meanwhile.
	f.object("deadp", StatusKilled, 0, "")
	for i := range 3 {
		f.object(fmt.Sprintf("kid%d", i), StatusReady, 0, "deadp")
	}
	if n, err := m.Reap(ctx); err != nil || n != 3 {
		t.Fatalf("the orphans must be reaped while ttl_expired is halted: reaped %d, %v", n, err)
	}
	if o, _ := f.st.GetObject(ctx, "kid0"); o.Status != StatusKilled || o.KillReason != ReapParentDead || o.KilledBy != "tw-reaper" {
		t.Fatalf("kid0: %s %q by %q", o.Status, o.KillReason, o.KilledBy)
	}
	if live, _ := f.st.CountLive(ctx, f.tn.ID, ""); live != flood {
		t.Fatalf("%d live objects, want the %d halted ones", live, flood)
	}
	if recs, _ = f.st.ListAudit(ctx, AuditFilter{Kinds: []string{"reap_halted"}}); len(recs) != 1 {
		t.Fatalf("a pass that stays halted must not write another reap_halted record: %d", len(recs))
	}

	// The operator decides they should die and lifts the cap: the pass
	// kills them and the condition clears.
	m.cfg.ReapMaxKills = -1
	if n, err := m.Reap(ctx); err != nil || n != flood {
		t.Fatalf("with the cap off: reaped %d, %v", n, err)
	}
	if st := m.reaperStatus(ctx); !st.OK || st.MaxKills != -1 || len(st.Halted) != 0 {
		t.Fatalf("status after resuming: %+v", st)
	}
	if !strings.Contains(f.logs.String(), "reaper resumed") {
		t.Error("no 'reaper resumed' log line")
	}
}

// TestReaperStatusV1: GET /v1/status carries the reaper (spec-checked by
// the suite), and a halted reason turns its ok and the top-level ok false
// on any replica, holder or not.
func TestReaperStatusV1(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	var st struct {
		OK     bool
		Reaper ReaperStatus
	}
	e.c.ok("GET", "/v1/status", nil, &st)
	if !st.OK || !st.Reaper.OK || st.Reaper.Holder || st.Reaper.MaxKills != DefaultReapMaxKills || len(st.Reaper.Halted) != 0 {
		t.Fatalf("status at rest: %+v", st)
	}
	ctx := context.Background()
	var tn struct{ TenantID string }
	e.c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	for i := range DefaultReapMaxKills + 1 {
		id := fmt.Sprintf("x%03d", i)
		if err := e.store.CreateObject(ctx, Object{ID: id, TenantID: tn.TenantID, Workload: "w", Namespace: "A", Name: id, Hostname: id, RootID: id,
			Status: StatusReady, TTLSeconds: 1, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := e.m.Reap(ctx); err != nil || n != 0 {
		t.Fatalf("one over the cap: reaped %d, %v", n, err)
	}
	e.c.ok("GET", "/v1/status", nil, &st)
	if st.OK || st.Reaper.OK || len(st.Reaper.Halted) != 1 || st.Reaper.Halted[0].Reason != ReapTTLExpired ||
		st.Reaper.Halted[0].Candidates != DefaultReapMaxKills+1 || len(st.Reaper.Halted[0].Objects) != reapSampleIDs || st.Reaper.Message == "" {
		t.Fatalf("status while halted: %+v", st)
	}
}
