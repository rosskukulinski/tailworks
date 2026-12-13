package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestCustodyJoinedHost: tw custody migrate and tw custody rotate on a
// host joined with tw up --join refuse (joined_host) before they open
// anything, and the fix names the command to run on the mgmt machine.
// There is no custody on a joined host: mgmt keeps it on the mgmt machine.
// Before, tw custody migrate opened (so created) a store in
// <state>/mgmt/mgmt.db there.
func TestCustodyJoinedHost(t *testing.T) {
	s := &state{Dir: t.TempDir(), Cfg: Config{Mode: ModeJoined, HostID: "h2", JoinMgmtURL: "https://tw-mgmt.t.ts.net", CreatedAt: "x"}}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		fix  string
	}{
		{[]string{"migrate", "--setec-url", "https://setec.t.ts.net"}, "tw custody migrate --setec-url https://setec.t.ts.net"},
		{[]string{"migrate", "--setec-url", "https://setec.t.ts.net", "--dry-run"}, "tw custody migrate --setec-url https://setec.t.ts.net"},
		{[]string{"rotate"}, "tw custody rotate"},
		{[]string{"rotate", "--dry-run"}, "tw custody rotate"},
	} {
		err := cmdCustody(append(c.args, "--state-dir", s.Dir))
		text := cliText(err)
		if cliCode(err) != "joined_host" || !strings.Contains(text, "joined to mgmt https://tw-mgmt.t.ts.net") || !strings.Contains(text, "no custody here") ||
			!strings.Contains(text, "on the mgmt machine: "+c.fix) || strings.Contains(text, "tw link") {
			t.Fatalf("tw custody %s on a joined host: %v\n%s", strings.Join(c.args, " "), err, text)
		}
	}
	for _, p := range []string{"mgmt", "backups"} {
		if fileExists(filepath.Join(s.Dir, p)) {
			t.Fatalf("tw custody on a joined host wrote %s", filepath.Join(s.Dir, p))
		}
	}
}
