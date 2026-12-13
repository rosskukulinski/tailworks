//go:build e2etwupgrade

package twupgrade

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/cliflow"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/internal/releasesig"
	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// TestJoinedHostFleetUpgrade (#751): a fleet upgrade run reaches a host
// joined with `tw up --join`. Two install.sh prefixes on testcontrol:
//
//   - A, the mgmt machine, runs the target release T (this tree stamped
//     VERSION's next patch) as a single-process tw up;
//   - B runs this tree's VERSION, joined to A's mgmt with the file
//     `tw host add` wrote. Its supervisor passes -self-upgrade to the host
//     agent, and tw status there says so.
//
// `tw upgrade import` puts T's tarball in mgmt's catalog and `tw upgrade
// fleet T` runs: mgmt pushes the release to B's host agent, which verifies
// it, runs its install.sh into B's prefix and exits 75; the supervisor
// re-executes itself from the prefix's new tw (same pid), which starts the
// new tw-hostd, and the run sees B re-register at T and finishes.
//
// Then `tw upgrade rollback` on B (#1086) puts VERSION back with the
// `tw backup` taken there before the run: tw.json and the host's hostd/
// go back, and nothing of a control plane (no store, no restore fence, no
// Postgres steps); B re-registers at VERSION.
//
// Last, `tw upgrade` on B to a T that doesn't start (#1098), with the
// empty <state>/mgmt/mgmt.db an older tw restore left on a joined host
// (#1063): the backup is tw.json alone, the automatic rollback puts it
// back with no restore fence and leaves that file alone, and B runs
// VERSION again. B never gets a <state>/mgmt of its own.
//
// The host agent trusts only the release keys built into it, so every
// binary here is built with the run's key in place of the pinned ones
// (go build -overlay on internal/releasesig/allowed_signers).
func TestJoinedHostFleetUpgrade(t *testing.T) {
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	root, err := nettest.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	vb, _ := os.ReadFile(filepath.Join(root, "VERSION"))
	hostV := strings.TrimSpace(string(vb))
	targetV := joinNextPatch(t, hostV)

	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	work := t.TempDir()
	signers := filepath.Join(work, "allowed_signers")
	if err := os.WriteFile(signers, []byte(releasesig.AuthorizedKey(pub, "e2e-twupgrade-join")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	relH := release{Version: hostV, Bins: joinBuildPinnedBins(t, root, hostV, signers), Key: key}.build(t, root, filepath.Join(work, "releases", "h"))
	catT := []byte(fmt.Sprintf(`[{"version": %q, "date": "2099-01-01", "notes": []}]`, targetV))
	binsT := joinBuildPinnedBins(t, root, targetV, signers)
	relT := release{Version: targetV, Bins: binsT, Key: key, Catalog: catT}.build(t, root, filepath.Join(work, "releases", "t"))

	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	api := newFakeAPI(t, "v"+targetV)
	base, err := hostdtest.ShortDir("tw-tj-")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(work, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"HOME="+home,
		"TW_RELEASE_SIGNERS="+signers, // install.sh's check (the host agent's own uses the built-in key)
		"TW_WORKERD="+wd,
		"TW_NO_UPDATE_CHECK=1",
		"TW_RELEASE_API="+api.URL,
		"TW_ALLOW_UNSIGNED=",
	)
	a := &machine{t: t, prefix: filepath.Join(base, "a"), app: work, env: env}
	b := &machine{t: t, prefix: filepath.Join(base, "b"), app: work, env: env}
	t.Cleanup(func() {
		if t.Failed() {
			for _, m := range []*machine{a, b} {
				for _, c := range []string{"supervisor", "mgmt", "hostd"} {
					bs, _ := os.ReadFile(filepath.Join(m.prefix, "logs", c+".log"))
					t.Logf("---- %s %s.log (tail)\n%s", filepath.Base(m.prefix), c, netd.Redact(string(bs[max(0, len(bs)-6000):])))
				}
			}
		}
		if os.Getenv("TW_KEEP") != "" {
			t.Logf("TW_KEEP: left %s", base)
			return
		}
		b.tw(work, "down")
		a.tw(work, "down", "--purge")
		os.RemoveAll(base)
	})
	joinInstall(t, relT, a.prefix, env)
	joinInstall(t, relH, b.prefix, env)

	// A: mgmt (and its embedded host h1) at T.
	keyFile := cliflow.WriteFakeOAuthFile(t, filepath.Join(work, "oauth.env"))
	a.must("up", "--oauth-client-file", keyFile, "--tailnet", "ttest.ts.net", "--yes", "--control-url", ctl.URL, "--tsapi-url", api.URL,
		"--hostname-prefix", "tw-tja-", "--mgmt-hostname", "tw-tj-mgmt", "--host-id", "h1")
	joinFile := filepath.Join(work, "h2.join.env")
	a.must("host", "add", "h2", "--out", joinFile)

	// B: joined at VERSION, taking fleet upgrades.
	b.must("up", "--join", joinFile, "--hostname-prefix", "tw-tjb-")
	var st struct {
		Healthy, SelfUpgrade bool
		Mode                 string
	}
	b.mustJSON(&st, "status")
	if !st.Healthy || st.Mode != "joined" || !st.SelfUpgrade {
		t.Fatalf("tw status on the joined host: %+v", st)
	}
	if out := b.must("status"); !strings.Contains(out, "fleet upgrade runs install releases here") {
		t.Fatalf("tw status on the joined host doesn't say it self-upgrades:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(b.prefix, "mgmt")); err == nil {
		t.Fatalf("tw up --join created %s: a joined host runs no mgmt (#1098)", filepath.Join(b.prefix, "mgmt"))
	}
	joinWaitHost(t, a, "h2")
	pid := b.supervisorPID()
	// B's backup at VERSION, for the rollback at the end: a fleet upgrade
	// run takes none on the host.
	var bk struct{ Backup string }
	b.mustJSON(&bk, "backup")

	// The run: T into the catalog, then the fleet upgrade.
	a.must("upgrade", "import", relT)
	var plan struct {
		From     struct{ Hosts map[string]string }
		Blockers []string
		Steps    []struct {
			Kind, Host, Status string
			SelfUpgrade        bool
		}
	}
	a.mustJSON(&plan, "upgrade", "fleet", targetV, "--plan")
	if len(plan.Blockers) > 0 || plan.From.Hosts["h2"] != hostV || !slices.ContainsFunc(plan.Steps, func(s struct {
		Kind, Host, Status string
		SelfUpgrade        bool
	}) bool {
		return s.Kind == "host" && s.Host == "h2" && s.SelfUpgrade && s.Status == "pending"
	}) {
		t.Fatalf("plan: %+v", plan)
	}
	var run struct{ ID string }
	a.mustJSON(&run, "upgrade", "fleet", targetV, "--yes", "--soak", "0s", "--settle", "3m", "--no-wait")
	t0 := time.Now()
	for {
		var r struct {
			State, Reason string
			Steps         []struct{ Kind, Host, Status, Phase, Detail, NeedsOperator string }
		}
		a.mustJSON(&r, "upgrade", "fleet", "status", run.ID)
		if r.State == "done" {
			break
		}
		if r.State != "running" || time.Since(t0) > 5*time.Minute {
			t.Fatalf("upgrade run %s: %s (%s): %+v", run.ID, r.State, r.Reason, r.Steps)
		}
		time.Sleep(time.Second)
	}
	t.Logf("✓ fleet upgrade run %s to %s done in %v", run.ID, targetV, time.Since(t0).Round(time.Second))

	// B runs T from its prefix, under the same supervisor process.
	if v, pv := b.read("VERSION"), b.read("VERSION.prev"); v != targetV || pv != hostV {
		t.Fatalf("B after the run: VERSION %s, VERSION.prev %s", v, pv)
	}
	if v := b.installedVersion(); v != targetV {
		t.Fatalf("B's tw is %s after the run", v)
	}
	if p := b.supervisorPID(); p != pid {
		t.Fatalf("B's supervisor is pid %d, was %d: it should re-execute in place", p, pid)
	}
	if sl := b.read(filepath.Join("logs", "supervisor.log")); !strings.Contains(sl, "restarting the supervisor from") {
		t.Fatalf("B's supervisor log doesn't show the restart:\n%s", sl)
	}
	joinWaitHost(t, a, "h2")
	plan.From.Hosts = nil
	a.mustJSON(&plan, "upgrade", "fleet", targetV, "--plan")
	if v := plan.From.Hosts["h2"]; v != targetV {
		t.Fatalf("mgmt says h2 runs %q after the run, want %s", v, targetV)
	}
	b.mustJSON(&st, "status")
	if !st.Healthy || !st.SelfUpgrade {
		t.Fatalf("tw status on the joined host after the run: %+v", st)
	}

	// A plain restart keeps it (the new tw, the same joined host).
	b.must("down")
	b.must("up")
	joinWaitHost(t, a, "h2")

	// tw upgrade rollback on B with its backup (#1086): VERSION is back,
	// with the backup's tw.json and hostd/, and nothing of a control plane.
	var rb struct {
		From, To, Mode, Store, Restored, SafetyBackup, Health string
		RestoreGeneration                                     int64
		Next                                                  []string
	}
	t0 = time.Now()
	b.mustJSON(&rb, "upgrade", "rollback", bk.Backup, "--yes")
	if rb.From != targetV || rb.To != hostV || rb.Mode != "restore" || rb.Store != "none" || rb.Restored != bk.Backup ||
		rb.Health != "ok" || rb.RestoreGeneration != 0 || len(rb.Next) > 0 || !strings.HasSuffix(rb.SafetyBackup, "-before-rollback") {
		t.Fatalf("tw upgrade rollback on the joined host: %+v", rb)
	}
	if _, err := os.Stat(filepath.Join(rb.SafetyBackup, "tw.json")); err != nil {
		t.Fatalf("the rollback didn't keep tw.json first: %v", err)
	}
	for _, p := range []string{filepath.Join(rb.SafetyBackup, "mgmt"), filepath.Join(b.prefix, "mgmt")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("the rollback on the joined host wrote %s", p)
		}
	}
	if v, pv := b.read("VERSION"), b.read("VERSION.prev"); v != hostV || pv != targetV {
		t.Fatalf("B after tw upgrade rollback: VERSION %s, VERSION.prev %s", v, pv)
	}
	if v := b.installedVersion(); v != hostV {
		t.Fatalf("B's tw is %s after tw upgrade rollback", v)
	}
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Second) {
		plan.From.Hosts = nil
		a.mustJSON(&plan, "upgrade", "fleet", targetV, "--plan")
		v := plan.From.Hosts["h2"]
		if v == hostV {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mgmt says h2 runs %q after tw upgrade rollback, want %s", v, hostV)
		}
	}
	joinWaitHost(t, a, "h2")
	b.mustJSON(&st, "status")
	if !st.Healthy || st.Mode != "joined" {
		t.Fatalf("tw status on the joined host after tw upgrade rollback: %+v", st)
	}
	t.Logf("✓ tw upgrade rollback %s → %s on the joined host, store %s, in %v", targetV, hostV, rb.Store, time.Since(t0).Round(time.Second))

	// tw upgrade on B to a T that doesn't start (#1098), with the empty
	// mgmt.db an older tw restore left on a joined host (#1063). Before,
	// the backup copied it and the rollback restored and fenced it, which
	// failed ("no such table: leases") with B left stopped.
	relBroken := release{Version: targetV, Bins: binsT, Key: key, BrokenUp: true}.build(t, root, filepath.Join(work, "releases", "t-broken"))
	leftover := filepath.Join(b.prefix, "mgmt", "mgmt.db")
	if err := os.MkdirAll(filepath.Dir(leftover), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pid = b.supervisorPID()
	t0 = time.Now()
	so, se, err := b.tw("", "upgrade", "--from", relBroken, "--yes", "--json", "--health-timeout", "10s")
	var ur struct {
		Upgraded, RolledBack bool
		Backup               string
	}
	json.Unmarshal([]byte(so), &ur)
	if err == nil || !strings.Contains(se, "upgrade_failed") || !strings.Contains(se, "tw.json restored from") || strings.Contains(se, "rollback failed") ||
		!strings.Contains(se, "tw logs --component hostd") || !ur.RolledBack || ur.Upgraded {
		t.Fatalf("tw upgrade on the joined host to a release that doesn't start: %v\nstdout: %s\nstderr: %s", err, so, netd.Redact(se))
	}
	if es, _ := os.ReadDir(ur.Backup); len(es) != 1 || es[0].Name() != "tw.json" {
		t.Fatalf("tw upgrade's backup %s on the joined host holds %v, want tw.json alone", ur.Backup, es)
	}
	if es, _ := os.ReadDir(filepath.Dir(leftover)); len(es) != 1 {
		t.Fatalf("%s after the rollback: %v, want the leftover mgmt.db alone", filepath.Dir(leftover), es)
	}
	if fi, err := os.Stat(leftover); err != nil || fi.Size() != 0 {
		t.Fatalf("the leftover %s after the rollback: %v %v (want it untouched: no restore, no fence)", leftover, fi, err)
	}
	if v, pv := b.read("VERSION"), b.read("VERSION.prev"); v != hostV || pv != targetV {
		t.Fatalf("B after the automatic rollback: VERSION %s, VERSION.prev %s", v, pv)
	}
	if v := b.installedVersion(); v != hostV {
		t.Fatalf("B's tw is %s after the automatic rollback", v)
	}
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Second) {
		st.Healthy, st.Mode = false, ""
		b.mustJSON(&st, "status")
		if st.Healthy && st.Mode == "joined" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tw status on the joined host after the automatic rollback: %+v", st)
		}
	}
	if p := b.supervisorPID(); p == 0 || p == pid {
		t.Fatalf("B's supervisor is pid %d after the automatic rollback (was %d): tw was not restarted", p, pid)
	}
	joinWaitHost(t, a, "h2")
	t.Logf("✓ tw upgrade to a %s that doesn't start rolled back to %s on the joined host (tw.json, no store), in %v", targetV, hostV, time.Since(t0).Round(time.Second))
}

// joinNextPatch is v with its patch number one higher.
func joinNextPatch(t *testing.T, v string) string {
	t.Helper()
	i := strings.LastIndex(v, ".")
	n, err := strconv.Atoi(v[i+1:])
	if i < 0 || err != nil {
		t.Fatalf("VERSION %q: want major.minor.patch", v)
	}
	return fmt.Sprintf("%s.%d", v[:i], n+1)
}

// joinBuildPinnedBins is buildBins with signers as the release keys built
// into the binaries.
func joinBuildPinnedBins(t *testing.T, root, v, signers string) string {
	t.Helper()
	ov := filepath.Join(t.TempDir(), "overlay.json")
	b, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(root, "internal", "releasesig", "allowed_signers"): signers}})
	if err := os.WriteFile(ov, b, 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	cmd := exec.Command("go", "build", "-trimpath", "-overlay", ov, "-ldflags", "-X "+vpkg+".Version="+v, "-o", out+"/", "./cmd/tw", "./cmd/tw-mgmt", "./cmd/tw-hostd")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build (%s, pinned run key): %v\n%s", v, err, b)
	}
	return out
}

// joinInstall runs tgz's install.sh into prefix.
func joinInstall(t *testing.T, tgz, prefix string, env []string) {
	t.Helper()
	stage := filepath.Join(t.TempDir(), "x")
	if err := releasesig.ExtractTarGz(tgz, stage); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", filepath.Join(stage, strings.TrimSuffix(filepath.Base(tgz), ".tar.gz"), "install.sh"), "--prefix", prefix)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("install.sh %s: %v\n%s", filepath.Base(tgz), err, out.String())
	}
}

// joinHostRow is the part of tw host ls --json joinWaitHost reads.
type joinHostRow struct {
	HostID, Status string
	Features       []string
}

// joinWaitHost waits until mgmt (on a) lists host id live with the
// self-upgrade feature.
func joinWaitHost(t *testing.T, a *machine, id string) {
	t.Helper()
	var hosts []joinHostRow
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		a.mustJSON(&hosts, "host", "ls")
		if slices.ContainsFunc(hosts, func(h joinHostRow) bool {
			return h.HostID == id && h.Status == "live" && slices.Contains(h.Features, "self-upgrade")
		}) {
			return
		}
	}
	t.Fatalf("host %s is not live with the self-upgrade feature on mgmt: %+v", id, hosts)
}
