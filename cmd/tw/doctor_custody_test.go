package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestDoctorCustodyKey (issue #971): the custody_key row skips where there
// is no file custody to check, says so on setec custody, reports the key's
// age from its modification time (the last rotation, or the install),
// warns past custodyKeyMaxAgeDays with the rotation as the fix, and fails
// on a key tw-mgmt would refuse or a rotation left unfinished.
func TestDoctorCustodyKey(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	if st, _, _ := doctorCustodyKey(nil, now); st != "skip" {
		t.Fatalf("nil state: %s", st)
	}
	if st, d, _ := doctorCustodyKey(&state{Dir: t.TempDir()}, now); st != "skip" || d != "tw up not run here" {
		t.Fatalf("unconfigured: %s %q", st, d)
	}
	remote := &state{Dir: t.TempDir(), Link: &Link{Endpoint: "mgmt.t.ts.net"}}
	if st, d, _ := doctorCustodyKey(remote, now); st != "skip" || !strings.Contains(d, "linked to mgmt.t.ts.net") {
		t.Fatalf("remote: %s %q", st, d)
	}
	joined := &state{Dir: t.TempDir(), Cfg: Config{Mode: ModeJoined, JoinMgmtURL: "https://mgmt.t.ts.net"}}
	if st, d, _ := doctorCustodyKey(joined, now); st != "skip" || !strings.Contains(d, "custody is on the mgmt machine") {
		t.Fatalf("joined: %s %q", st, d)
	}
	setec := &state{Dir: t.TempDir(), Cfg: Config{Tailnet: "t.ts.net", Custody: "setec", SetecURL: "https://secrets.t.ts.net"}}
	if st, d, fix := doctorCustodyKey(setec, now); st != "info" || !strings.Contains(d, "setec custody (https://secrets.t.ts.net): no custody key on this machine") || fix != "" {
		t.Fatalf("setec: %s %q %q", st, d, fix)
	}

	dir := t.TempDir()
	s := &state{Dir: dir, Cfg: Config{Tailnet: "t.ts.net", HostID: "h1"}}
	if st, d, _ := doctorCustodyKey(s, now); st != "skip" || !strings.Contains(d, "custody.key yet") {
		t.Fatalf("no key yet: %s %q", st, d)
	}
	custodyDir := filepath.Join(dir, "mgmt", "custody")
	if _, err := mgmt.OpenFileCustody(custodyDir); err != nil {
		t.Fatal(err)
	}
	keyPath := mgmt.CustodyKeyPath(custodyDir)
	age := func(days int) {
		t.Helper()
		mt := now.Add(-time.Duration(days)*24*time.Hour - time.Hour)
		if err := os.Chtimes(keyPath, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		days   int
		status string
		detail string
		fix    bool
	}{
		{0, "ok", ", 0 days old", false},
		{1, "ok", ", 1 day old", false},
		{90, "ok", ", 90 days old", false},
		{custodyKeyMaxAgeDays, "ok", ", 365 days old", false},
		{custodyKeyMaxAgeDays + 1, "warn", ", 366 days old; past 365 days", true},
		{900, "warn", ", 900 days old", true},
	} {
		age(c.days)
		st, d, fix := doctorCustodyKey(s, now)
		if st != c.status || !strings.Contains(d, c.detail) || (fix != "") != c.fix || !strings.HasPrefix(d, keyPath+" (file custody, AES-256-GCM) was created or last rotated on ") {
			t.Errorf("%d days: got %s %q fix=%q; want %s containing %q, fix=%v", c.days, st, d, fix, c.status, c.detail, c.fix)
		}
		if c.fix && (!strings.Contains(fix, "tw custody rotate --state-dir "+dir) || !strings.Contains(fix, "Rotating the custody key")) {
			t.Errorf("%d days: fix %q", c.days, fix)
		}
	}
	// A clock behind the key's time is 0 days, not negative.
	age(-3)
	if st, d, _ := doctorCustodyKey(s, now); st != "ok" || !strings.Contains(d, ", 0 days old") {
		t.Fatalf("clock behind: %s %q", st, d)
	}
	// The summary line's fact is the age (doctor_render.go).
	if m := metaOf("custody_key"); m.group != "Storage" || m.fact(keyPath+" (file custody, AES-256-GCM) was created or last rotated on 2026-12-10, 3 days old") != "3 days" {
		t.Fatalf("meta: group %q fact %q", m.group, m.fact("x, 3 days old"))
	}

	// A key other users can read: tw-mgmt refuses it.
	os.Chmod(keyPath, 0o644)
	if st, d, fix := doctorCustodyKey(s, now); st != "fail" || !strings.Contains(d, "mode 0644") || fix != "chmod 600 "+keyPath {
		t.Fatalf("0644 key: %s %q %q", st, d, fix)
	}
	os.Chmod(keyPath, 0o600)
	// A damaged key.
	short := make([]byte, 16)
	rand.Read(short)
	os.WriteFile(keyPath, short, 0o600)
	if st, d, fix := doctorCustodyKey(s, now); st != "fail" || !strings.Contains(d, "is 16 bytes, not the 32") || !strings.Contains(fix, "tw restore") {
		t.Fatalf("short key: %s %q %q", st, d, fix)
	}
	// An interrupted rotation beats everything else: the install can't start.
	stray := make([]byte, 32)
	rand.Read(stray)
	os.WriteFile(mgmt.CustodyNewKeyPath(custodyDir), stray, 0o600)
	if st, d, fix := doctorCustodyKey(s, now); st != "fail" || !strings.Contains(d, "rotation was interrupted") || !strings.Contains(fix, "tw custody rotate --state-dir "+dir) {
		t.Fatalf("interrupted rotation: %s %q %q", st, d, fix)
	}
}
