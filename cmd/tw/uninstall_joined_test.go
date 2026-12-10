package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestUninstallJoinedHost (#752): on a host joined with tw up --join there
// is no local mgmt, so tw uninstall goes ahead without --force: no purge,
// no node deletion with a credential, the state dir and prefix removed,
// and tw host rm on the mgmt machine left for you.
func TestUninstallJoinedHost(t *testing.T) {
	e := newUninstallEnv(t)
	e.install(t, e.state)
	e.write(t, "tw.json", `{"v":1,"mode":"joined","hostID":"h2","joinMgmtURL":"http://tw-mgmt.example.ts.net","controlURL":"https://controlplane.tailscale.com"}`)
	e.write(t, "hostd/tsnet/tailscaled.state", "{}")
	e.write(t, "logs/supervisor.log", "")

	// Without --yes: the confirmation, not uninstall_blocked; no tw backup
	// (a joined host has no mgmt.db).
	_, out, err := e.run(t)
	if cliCode(err) != "confirmation_required" {
		t.Fatalf("no --yes: %v, want confirmation_required", err)
	}
	if txt := cliText(err); !strings.Contains(txt, "host h2") || strings.Contains(txt, "tw backup") || strings.Contains(txt, "mgmt.db") {
		t.Errorf("refusal: %s", txt)
	}
	if strings.Contains(out, "tw down --purge") || !strings.Contains(out, "joined to mgmt http://tw-mgmt.example.ts.net") {
		t.Errorf("plan:\n%s", out)
	}

	res, _, err := e.run(t, "--yes", "--json")
	if err != nil {
		t.Fatalf("tw uninstall on a joined host: %v", err)
	}
	if !res.Done || len(e.deleted) != 0 || len(res.Killed) != 0 {
		t.Fatalf("done %v, nodes deleted %v, killed %v", res.Done, e.deleted, res.Killed)
	}
	for _, p := range append(append([]string{}, stateEntries...), prefixEntries...) {
		if exists(filepath.Join(e.state, p)) {
			t.Errorf("%s is left", p)
		}
	}
	if exists(e.state) {
		t.Errorf("%s is left", e.state)
	}
	man := strings.Join(res.Manual, "\n")
	if !strings.Contains(man, "tw host drain h2 && tw host rm h2") {
		t.Errorf("manual steps don't say tw host rm:\n%s", man)
	}
	for _, not := range []string{"admin console", "OAuth client", "tailnet policy"} {
		if strings.Contains(man, not) {
			t.Errorf("manual steps say %q on a joined host:\n%s", not, man)
		}
	}
}

// TestUninstallJoinedKeepState: --keep-state on a joined host keeps
// tw.json and the host's node state, so a later tw up restarts it.
func TestUninstallJoinedKeepState(t *testing.T) {
	e := newUninstallEnv(t)
	e.install(t, e.state)
	e.write(t, "tw.json", `{"v":1,"mode":"joined","hostID":"h2","joinMgmtURL":"http://tw-mgmt.example.ts.net"}`)
	e.write(t, "hostd/tsnet/tailscaled.state", "{}")
	if _, _, err := e.run(t, "--keep-state", "--yes", "--json"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"tw.json", "hostd/tsnet/tailscaled.state"} {
		if !exists(filepath.Join(e.state, p)) {
			t.Errorf("--keep-state deleted %s", p)
		}
	}
	if exists(filepath.Join(e.state, "bin")) {
		t.Error("the install is left")
	}
}
