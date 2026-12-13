package mgmt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestUpgradeRunDowngradeFlag (#886): the push order carries `downgrade`
// only for a run the operator started with it; without it a host newer
// than the target is skipped (with the hint), and a host that refuses an
// order as a downgrade pauses the run at once, with its reason made
// printable and a deny in the audit trail.
func TestUpgradeRunDowngradeFlag(t *testing.T) {
	t.Parallel()
	// mgmt runs `to` (the next minor, so it isn't in the built-in catalog);
	// h-old runs a patch of the line before, h-new a later patch of `to`'s
	// line: both inside the skew window.
	to, old := nextMinorAndPatch(t)
	newer := strings.TrimSuffix(to, ".0") + ".3"
	e := newVersionedEnv(t, to)
	name := "tailworks-" + to + "-linux-amd64.tar.gz"
	dir := filepath.Join(e.m.cfg.ReleaseDir, to)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tgz := []byte("not really a tarball")
	sum := sha256.Sum256(tgz)
	os.WriteFile(filepath.Join(dir, name), tgz, 0o644)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(hex.EncodeToString(sum[:])+"  "+name+"\n"), 0o644)
	e.c.ok("POST", "/v1/releases", map[string]any{"entries": []map[string]any{{"version": to, "date": "2027-01-01", "notes": []any{}}}}, nil)

	// The hosts' push API: every order is recorded; the answer is hostd's
	// 202, or its downgrade refusal (with a terminal escape in the message,
	// as a hostile host could send) while refuse is set.
	var mu sync.Mutex
	var orders []map[string]any
	refuse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var o map[string]any
		json.NewDecoder(r.Body).Decode(&o)
		mu.Lock()
		orders = append(orders, o)
		rf := refuse
		mu.Unlock()
		w.Header().Set("content-type", "application/json")
		if rf {
			w.WriteHeader(409)
			w.Write([]byte(`{"code":"downgrade_refused","message":"this host runs tw ` + newer + ` and ` + to + ` is older; the order is not marked as a downgrade\u001b[2J"}`))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"ok":true,"installing":"` + to + `"}`))
	}))
	defer srv.Close()
	setRefuse := func(v bool) {
		mu.Lock()
		refuse = v
		mu.Unlock()
	}
	lastOrder := func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		if len(orders) == 0 {
			return nil
		}
		return orders[len(orders)-1]
	}
	reg := func(id, v string) {
		t.Helper()
		e.asHost(id).ok("PUT", "/v1/hosts/"+id, map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "version": v,
			"os": "linux", "arch": "amd64", "features": []string{"self-upgrade"}}, nil)
		e.m.mu.Lock()
		e.m.pushURLs[id] = srv.URL // a registration without a node clears the cache
		e.m.mu.Unlock()
	}
	reg("h-old", old)
	reg("h-new", newer)
	ctx := context.Background()
	drive := func(id string, until func(UpgradeRun) bool) UpgradeRun {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			e.m.driveUpgrades(ctx)
			r, _, err := e.m.GetUpgrade(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if until(r) {
				return r
			}
			time.Sleep(20 * time.Millisecond)
		}
		r, _, _ := e.m.GetUpgrade(ctx, id)
		t.Fatalf("run stuck: %+v", r)
		return r
	}
	stepOf := func(r UpgradeRun, host string) UpgradeStep {
		for _, s := range r.Steps {
			if s.Host == host {
				return s
			}
		}
		t.Fatalf("no step for %s: %+v", host, r.Steps)
		return UpgradeStep{}
	}
	hostStep := func(p UpgradePlan, host string) UpgradeStep {
		for _, s := range p.Steps {
			if s.Host == host {
				return s
			}
		}
		t.Fatalf("no step for %s: %+v", host, p.Steps)
		return UpgradeStep{}
	}

	// Plans. Without the flag the newer host is skipped, with the hint;
	// with it, it has a self-upgrade step that says it is a downgrade.
	var plan UpgradePlan
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": to, "dryRun": true}, &plan)
	if plan.Downgrade || len(plan.Blockers) != 0 {
		t.Fatalf("plan: %+v", plan)
	}
	if st := hostStep(plan, "h-new"); st.Status != "skipped" || !strings.Contains(st.Detail, "newer than "+to) || !strings.Contains(st.Detail, "--downgrade") {
		t.Fatalf("newer host without the flag: %+v", st)
	}
	if st := hostStep(plan, "h-old"); st.Status != "pending" || !st.SelfUpgrade || strings.Contains(st.Detail, "downgrade") {
		t.Fatalf("older host without the flag: %+v", st)
	}
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": to, "dryRun": true, "downgrade": true}, &plan)
	if !plan.Downgrade || len(plan.Blockers) != 0 {
		t.Fatalf("downgrade plan: %+v", plan)
	}
	if st := hostStep(plan, "h-new"); st.Status != "pending" || !st.SelfUpgrade || st.Artifact != name || !strings.Contains(st.Detail, "a downgrade from "+newer) {
		t.Fatalf("newer host with the flag: %+v", st)
	}
	if st := hostStep(plan, "h-old"); st.Status != "pending" || strings.Contains(st.Detail, "downgrade") {
		t.Fatalf("older host with the flag (an upgrade for it): %+v", st)
	}
	// The target may not be older than mgmt, flag or not (0.1.0 is in the
	// built-in catalog).
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": "0.1.0", "dryRun": true, "downgrade": true}, &plan)
	if !slices.ContainsFunc(plan.Blockers, func(b string) bool { return strings.Contains(b, "older than this tw-mgmt") }) {
		t.Fatalf("a target below mgmt with the flag: %+v", plan.Blockers)
	}

	// A run without the flag whose host refuses the order (it knows better
	// than mgmt's record what it runs) pauses at once, not after --settle.
	setRefuse(true)
	var run UpgradeRun
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": to, "hosts": []string{"h-old"}, "soakSeconds": 0, "settleSeconds": 3600}, &run)
	r := drive(run.ID, func(r UpgradeRun) bool { return r.State == "paused" })
	if !strings.Contains(r.Reason, "host h-old refused the upgrade order") || !strings.Contains(r.Reason, "downgrade_refused") || !strings.Contains(r.Reason, "this host runs tw "+newer) {
		t.Fatalf("paused reason %q", r.Reason)
	}
	if strings.ContainsRune(r.Reason, 0x1b) || !strings.Contains(r.Reason, "?[2J") {
		t.Fatalf("the host's message was not made printable: %q", r.Reason)
	}
	if st := stepOf(r, "h-old"); st.Detail != r.Reason || st.Phase != "push" {
		t.Fatalf("paused step: %+v", st)
	}
	if o := lastOrder(); o == nil || o["version"] != to || o["downgrade"] != nil {
		t.Fatalf("the order of a run without the flag: %v", o)
	}
	var audit struct {
		Items []AuditRecord `json:"items"`
	}
	e.c.ok("GET", "/v1/audit?kind=deny", nil, &audit)
	denies := 0
	for _, rec := range audit.Items {
		if rec.Kind == "deny" && rec.Code == "downgrade_refused" && rec.ActingFor == "upgrade:"+run.ID {
			denies++
		}
	}
	if denies != 1 {
		t.Fatalf("%d downgrade_refused deny records, want 1", denies)
	}
	e.c.ok("POST", "/v1/upgrades/"+run.ID+"/actions", map[string]any{"action": "abort"}, &r)
	var h struct{ CordonedAt int64 }
	e.c.ok("GET", "/v1/hosts/h-old", nil, &h)
	if h.CordonedAt != 0 {
		t.Fatal("h-old still cordoned after the abort")
	}

	// The same run with a host that accepts: the order has no mark, and
	// the run completes once the host re-registers at the target.
	setRefuse(false)
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": to, "hosts": []string{"h-old"}, "soakSeconds": 0, "settleSeconds": 60}, &run)
	if run.Downgrade {
		t.Fatalf("run without the flag marked as a downgrade: %+v", run)
	}
	drive(run.ID, func(r UpgradeRun) bool { return stepOf(r, "h-old").Phase == "wait" })
	if o := lastOrder(); o == nil || o["version"] != to || o["name"] != name || o["downgrade"] != nil {
		t.Fatalf("upgrade order: %v", o)
	}
	reg("h-old", to)
	drive(run.ID, func(r UpgradeRun) bool { return r.State == "done" })

	// With the flag: the newer host gets the order, marked; the run waits
	// for it to re-register at exactly the target.
	e.c.ok("POST", "/v1/upgrades", map[string]any{"to": to, "hosts": []string{"h-new"}, "downgrade": true, "soakSeconds": 0, "settleSeconds": 60}, &run)
	if !run.Downgrade || run.Plan == nil || !run.Plan.Downgrade {
		t.Fatalf("downgrade run: %+v", run)
	}
	r = drive(run.ID, func(r UpgradeRun) bool { return stepOf(r, "h-new").Phase == "wait" })
	if o := lastOrder(); o == nil || o["version"] != to || o["runID"] != run.ID || o["downgrade"] != true {
		t.Fatalf("downgrade order: %v", o)
	}
	// Still at the newer release (the host hasn't restarted): not done.
	reg("h-new", newer)
	for range 3 {
		e.m.driveUpgrades(ctx)
	}
	if r, _, _ = e.m.GetUpgrade(ctx, run.ID); stepOf(r, "h-new").Phase != "wait" {
		t.Fatalf("a host still on %s counted as downgraded: %+v", newer, stepOf(r, "h-new"))
	}
	reg("h-new", to)
	r = drive(run.ID, func(r UpgradeRun) bool { return r.State == "done" })
	if st := stepOf(r, "h-new"); st.Status != "done" || st.Detail != "runs "+to {
		t.Fatalf("downgraded host step: %+v", st)
	}
	var list struct{ Items []UpgradeRun }
	e.c.ok("GET", "/v1/upgrades", nil, &list)
	if len(list.Items) != 3 || !list.Items[0].Downgrade || list.Items[1].Downgrade || list.Items[2].Downgrade {
		t.Fatalf("runs: %+v", list.Items)
	}
}

// TestPushErrorReadsHostBody: a non-2xx push answer keeps the host's code
// and message (clipped, printable); a body that isn't hostd's error is just
// the status.
func TestPushErrorReadsHostBody(t *testing.T) {
	t.Parallel()
	answers := map[string]string{
		"/refused": `{"code":"downgrade_refused","message":"this host runs tw 0.7.1\n` + strings.Repeat("x", 400) + `"}`,
		"/plain":   `nope`,
		"/badcode": `{"code":"Not A Code","message":"m"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		w.Write([]byte(answers[r.URL.Path]))
	}))
	defer srv.Close()
	m := &Mgmt{pushURLs: map[string]string{"h1": srv.URL}}
	err := m.pushJSON(context.Background(), "h1", "/refused", map[string]any{}, nil)
	pe := downgradeRefused(err)
	if pe == nil || pe.StatusCode != 409 || pe.Code != "downgrade_refused" {
		t.Fatalf("refused: %v (%+v)", err, pe)
	}
	if strings.ContainsRune(pe.Message, '\n') || !strings.HasPrefix(pe.Message, "this host runs tw 0.7.1?") || !strings.HasSuffix(pe.Message, "…") || len([]rune(pe.Message)) != 301 {
		t.Fatalf("message not clipped and printable: %q", pe.Message)
	}
	if !strings.HasPrefix(err.Error(), "push /refused: 409 Conflict: downgrade_refused: this host runs") {
		t.Fatalf("error text %q", err)
	}
	for _, p := range []string{"/plain", "/badcode"} {
		err := m.pushJSON(context.Background(), "h1", p, nil, nil)
		if downgradeRefused(err) != nil {
			t.Fatalf("%s taken as a downgrade refusal: %v", p, err)
		}
		var got *pushError
		if !errors.As(err, &got) || got.Code != "" || !strings.HasPrefix(err.Error(), "push "+p+": 409 Conflict") {
			t.Fatalf("%s: %v", p, err)
		}
	}
}
