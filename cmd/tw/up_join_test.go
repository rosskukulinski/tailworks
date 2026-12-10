package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// upJoinTestFile writes a join file as `tw host add` does.
func upJoinTestFile(t *testing.T, dir, hostID string) string {
	t.Helper()
	hj := hostJoin{AuthKey: "tskey-auth-kTEST-" + strings.Repeat("x", 20), RegistrationSecret: "secret", ControlURL: "https://control.example"}
	p := filepath.Join(dir, hostID+".join.env")
	if err := os.WriteFile(p, hj.hostJoinFileContent(hostID, "http://tw-mgmt.example.ts.net"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// upJoinErr runs tw up and returns its CLI error's code and text.
func upJoinErr(t *testing.T, args ...string) (string, string) {
	t.Helper()
	err := cmdUp(args)
	var ce *cliErr
	if !errors.As(err, &ce) {
		t.Fatalf("tw up %v: want a cli error, got %v", args, err)
	}
	return ce.Code, strings.Join(append(append([]string{ce.Message}, ce.Lines...), ce.Fix...), "\n")
}

// TestUpJoinRefusesControlPlaneFlags (#744): every control-plane flag given
// with --join is a bad_request naming it; its default value (tw upgrade's
// restart passes --apply-policy=false) is not.
func TestUpJoinRefusesControlPlaneFlags(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	jf := upJoinTestFile(t, dir, "h2")
	st := filepath.Join(dir, "st")
	val := map[string]string{
		"audit-max-age":     "1h",
		"audit-max-records": "5",
		"control":           "headscale",
		"control-url":       "https://hs.example",
		"custody":           "setec",
		"db":                "postgres://db.example/tw",
		"warm-keys":         "3",
	}
	bools := map[string]bool{"apply-policy": true, "local-dev": true, "separate-host": true}
	for _, n := range upJoinControlFlags {
		arg := "--" + n + "=" + "x"
		if v, ok := val[n]; ok {
			arg = "--" + n + "=" + v
		}
		if bools[n] {
			arg = "--" + n
		}
		c, txt := upJoinErr(t, "--state-dir", st, "--join", jf, arg)
		if c != "bad_request" || !strings.Contains(txt, "--"+n) {
			t.Errorf("tw up --join %s: %s\n%s", arg, c, txt)
		}
	}
	// The flag's default is no refusal: the join file's check comes next.
	c, txt := upJoinErr(t, "--state-dir", st, "--join", filepath.Join(dir, "missing.env"), "--apply-policy=false")
	if c != "bad_request" || !strings.Contains(txt, "does not exist") {
		t.Errorf("--apply-policy=false: %s\n%s", c, txt)
	}
	// The host ID comes from the file.
	c, txt = upJoinErr(t, "--state-dir", st, "--join", jf, "--host-id", "h9")
	if c != "bad_request" || !strings.Contains(txt, "--host-id") || !strings.Contains(txt, "h2") {
		t.Errorf("--host-id h9 with h2's file: %s\n%s", c, txt)
	}
}

// TestUpJoinRefusesBadJoinFile: a missing, unreadable or incomplete join
// file is a bad_request whose fix is tw host add.
func TestUpJoinRefusesBadJoinFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	st := filepath.Join(dir, "st")
	old := filepath.Join(dir, "old.join.env") // the two-key file of an older tw host add
	os.WriteFile(old, []byte("TS_AUTHKEY=tskey-auth-x\nTW_REGISTRATION_SECRET=s\n"), 0o600)
	nomgmt := filepath.Join(dir, "nomgmt.join.env")
	os.WriteFile(nomgmt, []byte("TS_AUTHKEY=tskey-auth-x\nTW_REGISTRATION_SECRET=s\nTW_HOST_ID=h2\nTW_MGMT_URL=tw-mgmt\n"), 0o600)
	for name, c := range map[string]struct{ path, want string }{
		"missing":     {filepath.Join(dir, "nope.env"), "does not exist"},
		"unreadable":  {dir, "is a directory"},
		"older":       {old, "TW_HOST_ID, TW_MGMT_URL"},
		"not-a-url":   {nomgmt, "not an http(s) URL"},
		"no-secrets":  {writeFile(t, dir, "x.env", "TW_HOST_ID=h2\nTW_MGMT_URL=http://m\n"), "TS_AUTHKEY, TW_REGISTRATION_SECRET"},
		"empty-value": {writeFile(t, dir, "y.env", "TS_AUTHKEY=\nTW_REGISTRATION_SECRET=s\nTW_HOST_ID=h2\nTW_MGMT_URL=http://m\n"), "TS_AUTHKEY"},
	} {
		code, txt := upJoinErr(t, "--state-dir", st, "--join", c.path)
		if code != "bad_request" || !strings.Contains(txt, c.want) || !strings.Contains(txt, "tw host add") {
			t.Errorf("%s: %s\n%s", name, code, txt)
		}
	}
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestUpJoinRefusesControlPlaneState: a state dir that holds a control
// plane (single or separate-host) is state_conflict.
func TestUpJoinRefusesControlPlaneState(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	jf := upJoinTestFile(t, dir, "h2")
	for _, mode := range []string{ModeSingle, ModeSeparate, ""} {
		st := filepath.Join(dir, "st-"+mode)
		s := &state{Dir: st, Cfg: Config{Tailnet: "example.ts.net", Mode: mode, MintMode: "oauth", HostID: "h-local"}}
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
		c, txt := upJoinErr(t, "--state-dir", st, "--join", jf)
		if c != "state_conflict" || !strings.Contains(txt, "--state-dir") || !strings.Contains(txt, "tw down --purge") {
			t.Errorf("mode %q: %s\n%s", mode, c, txt)
		}
	}
	// A joined host whose node has joined: --join again is a conflict too.
	st := filepath.Join(dir, "st-joined")
	s := &state{Dir: st, Cfg: Config{Mode: ModeJoined, HostID: "h2", JoinMgmtURL: "http://tw-mgmt.example.ts.net"}}
	s.save()
	os.MkdirAll(s.hostTsnetDir(), 0o700)
	os.WriteFile(filepath.Join(s.hostTsnetDir(), "tailscaled.state"), []byte("{}"), 0o600)
	if c, txt := upJoinErr(t, "--state-dir", st, "--join", jf); c != "state_conflict" || !strings.Contains(txt, "already runs host h2") {
		t.Errorf("joined twice: %s\n%s", c, txt)
	}
	// A plain tw up on a joined state dir takes the joined path: the
	// control-plane flags are refused there as well.
	if c, txt := upJoinErr(t, "--state-dir", st, "--oauth-client-file", "x"); c != "bad_request" || !strings.Contains(txt, "--oauth-client-file") {
		t.Errorf("tw up --oauth-client-file on a joined host: %s\n%s", c, txt)
	}
}

// TestUpJoinNoOAuthClient: tw up --join on the default state dir (where a
// control-plane tw up reads, or asks for, ~/.config/tailworks/oauth.env)
// neither reads nor rewrites the OAuth client file: it gets as far as the
// host's own flags (a bad --worker-internet stops it there) without it.
func TestUpJoinNoOAuthClient(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TW_STATE_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	oauth := defaultOAuthFile()
	os.MkdirAll(filepath.Dir(oauth), 0o700)
	// Unusable as a client (no ID, not 0600): any read of it would fail
	// tw up with another error, and tightenSecretFile would chmod it.
	if err := os.WriteFile(oauth, []byte("not an oauth client\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(oauth, 0o644)
	jf := upJoinTestFile(t, home, "h2")
	c, txt := upJoinErr(t, "--join", jf, "--worker-internet", "bogus")
	if c != "bad_request" || !strings.Contains(txt, "--worker-internet") {
		t.Fatalf("tw up --join: %s\n%s", c, txt)
	}
	if st, err := os.Stat(oauth); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("the OAuth client file was touched: %v %v", st.Mode(), err)
	}
	if _, err := os.Stat(jf); err != nil {
		t.Fatalf("a refused tw up --join must keep the join file: %v", err)
	}
	// Control: a plain tw up there does go for the OAuth client (tightens
	// it, then can't read a client from it).
	if c, txt := upJoinErr(t, "--yes", "--worker-internet", "bogus"); c != "bad_request" || !strings.Contains(txt, "OAuth client") {
		t.Fatalf("control tw up: %s\n%s", c, txt)
	}
	if st, _ := os.Stat(oauth); st.Mode().Perm() != 0o600 {
		t.Fatalf("control tw up left the OAuth client file %v", st.Mode())
	}
}
