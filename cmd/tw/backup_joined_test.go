package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/schema"
	_ "modernc.org/sqlite"
)

// TestBackupRestoreJoinedHost is tw backup and tw restore on a host joined
// with tw up --join (issue #1063). There is no control plane on it, so the
// backup is hostd/ and tw.json with "store": "none": no mgmt/, no empty
// mgmt.db, no schema, no custody line in the output. tw restore of it puts
// hostd/ back and exits 0 without a restore fence, keeping what it replaced
// in a safety backup that restores the same way. A control-plane backup is
// refused on the joined host, and the host's backup on a control plane;
// so is what an older tw wrote there ("sqlite" and an empty mgmt.db), which
// the joined host restores.
func TestBackupRestoreJoinedHost(t *testing.T) {
	dir := t.TempDir()
	s := &state{Dir: dir, Cfg: Config{Mode: ModeJoined, HostID: "h-joined", JoinMgmtURL: "https://tw-mgmt.t.ts.net", CreatedAt: "x"}}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	do := filepath.Join(dir, "hostd", "tenants", "t1", "workloads", "app", "do")
	if err := os.MkdirAll(do, 0o700); err != nil {
		t.Fatal(err)
	}
	// One object's database (copied with VACUUM INTO) and a plain file
	// (copied as it is), as hostd's DO storage holds them.
	writeDO := func(n int) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(do, "object.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, q := range []string{"CREATE TABLE IF NOT EXISTS c (n INTEGER NOT NULL)", "DELETE FROM c", "INSERT INTO c VALUES (" + strconv.Itoa(n) + ")"} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(do, "metadata"), []byte("m"+strconv.Itoa(n)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readDO := func(p string) (n int, meta string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(p, "object.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRow("SELECT n FROM c").Scan(&n); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(p, "metadata"))
		return n, string(b)
	}
	writeDO(1)

	// tw backup: hostd/ and tw.json, store none, no mgmt/, no custody line.
	out := filepath.Join(t.TempDir(), "bk")
	stdout, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", dir, "--out", out}) })
	if err != nil {
		t.Fatalf("tw backup on a joined host: %v\n%s", err, stdout)
	}
	if strings.Contains(stdout, "custody key") || !strings.Contains(stdout, "tw restore "+out) || !strings.Contains(stdout, "no control plane") {
		t.Fatalf("tw backup output:\n%s", stdout)
	}
	var m backupManifest
	b, err := os.ReadFile(filepath.Join(out, backupManifestName))
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatalf("manifest: %v %s", err, b)
	}
	if m.Store != storeNone || m.Custody != storeNone || m.Schema != nil || m.Hostd == nil ||
		strings.Join(m.Hostd.Workloads, ",") != "t1/app" || m.Hostd.Databases != 1 || m.Hostd.Files != 1 {
		t.Fatalf("manifest: %s", b)
	}
	for _, n := range m.NotIncluded {
		if strings.Contains(n, "registry") {
			t.Fatalf("a joined host's backup lists mgmt's registry as not included: %s", b)
		}
	}
	if !strings.Contains(strings.Join(m.NotIncluded, "\n"), "tw backup on the mgmt machine (https://tw-mgmt.t.ts.net)") {
		t.Fatalf("not included doesn't say where the control plane's backup is taken: %s", b)
	}
	if fileExists(filepath.Join(out, "mgmt")) {
		t.Fatal("a joined host's backup has a mgmt/ directory")
	}
	for _, f := range []string{"tw.json", "hostd/tenants/t1/workloads/app/do/object.sqlite", "hostd/tenants/t1/workloads/app/do/metadata"} {
		if !fileExists(filepath.Join(out, f)) {
			t.Fatalf("backup has no %s", f)
		}
	}
	if n, meta := readDO(filepath.Join(out, "hostd", "tenants", "t1", "workloads", "app", "do")); n != 1 || meta != "m1" {
		t.Fatalf("the backup's DO storage: %d %q", n, meta)
	}
	// --json matches schema/cli.schema.json, and --hostd=false is refused:
	// it would copy nothing.
	jsonOut, err := captureStdout(t, func() error {
		return cmdBackup([]string{"--state-dir", dir, "--out", filepath.Join(t.TempDir(), "bk2"), "--json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &v); err != nil {
		t.Fatalf("--json: %v\n%s", err, jsonOut)
	}
	if probs, err := schema.CheckCLI("backup", v); err != nil || len(probs) > 0 {
		t.Fatalf("tw backup --json against the schema: %v %v", probs, err)
	}
	if err := cmdBackup([]string{"--state-dir", dir, "--out", filepath.Join(t.TempDir(), "bk3"), "--hostd=false", "--json"}); cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "joined host") {
		t.Fatalf("tw backup --hostd=false on a joined host: %v", err)
	}

	// Changes after the backup; tw restore puts the backup's hostd/ back,
	// leaves tw.json alone and creates no mgmt/.
	writeDO(2)
	s.Cfg.HostID = "h-after"
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	if err := cmdRestore([]string{out, "--state-dir", dir, "--json"}); cliCode(err) != "confirmation_required" {
		t.Fatalf("restore without --yes (no terminal): %v", err)
	}
	stdout, err = captureStdout(t, func() error { return cmdRestore([]string{out, "--state-dir", dir, "--yes"}) })
	if err != nil {
		t.Fatalf("tw restore on a joined host: %v\n%s", err, stdout)
	}
	if strings.Contains(stdout, "fence    ") || !strings.Contains(stdout, "next: tw up") {
		t.Fatalf("tw restore output:\n%s", stdout)
	}
	if n, meta := readDO(do); n != 1 || meta != "m1" {
		t.Fatalf("DO storage after the restore: %d %q (want the backup's 1 m1)", n, meta)
	}
	if fileExists(filepath.Join(dir, "mgmt")) {
		t.Fatal("tw restore on a joined host created <state>/mgmt")
	}
	s2, err := openState(dir)
	if err != nil || !s2.Cfg.joined() || s2.Cfg.HostID != "h-after" {
		t.Fatalf("tw.json after the restore: %+v %v (want it untouched)", s2.Cfg, err)
	}
	// What was replaced is kept, with a manifest that restores the same way.
	safety, _ := filepath.Glob(filepath.Join(dir, "backups", "*-before-restore"))
	if len(safety) != 1 || !strings.Contains(stdout, safety[0]) {
		t.Fatalf("safety backups: %v\n%s", safety, stdout)
	}
	if n, meta := readDO(filepath.Join(safety[0], "hostd", "tenants", "t1", "workloads", "app", "do")); n != 2 || meta != "m2" {
		t.Fatalf("the safety backup's DO storage: %d %q", n, meta)
	}
	var sm backupManifest
	if b, err := os.ReadFile(filepath.Join(safety[0], backupManifestName)); err != nil || json.Unmarshal(b, &sm) != nil || sm.Store != storeNone || sm.Hostd == nil {
		t.Fatalf("the safety backup's manifest: %v %s", err, b)
	}
	jsonOut, err = captureStdout(t, func() error { return cmdRestore([]string{safety[0], "--state-dir", dir, "--yes", "--json"}) })
	if err != nil {
		t.Fatalf("tw restore of the safety backup: %v", err)
	}
	var rv map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &rv); err != nil || rv["store"] != storeNone || rv["hostd"] != true {
		t.Fatalf("tw restore --json: %v\n%s", err, jsonOut)
	}
	if probs, err := schema.CheckCLI("restore", rv); err != nil || len(probs) > 0 {
		t.Fatalf("tw restore --json against the schema: %v %v", probs, err)
	}
	if n, meta := readDO(do); n != 2 || meta != "m2" {
		t.Fatalf("DO storage after restoring the safety backup: %d %q", n, meta)
	}

	// A control-plane backup is refused on the joined host, before anything
	// moves; so is a tw upgrade backup taken here (tw.json only).
	kept, _ := filepath.Glob(filepath.Join(dir, "backups", "*"))
	if len(kept) != 2 { // the two restores kept what they replaced, apart
		t.Fatalf("safety backups after two restores: %v", kept)
	}
	cp := filepath.Join(t.TempDir(), "cp")
	os.MkdirAll(filepath.Join(cp, "mgmt"), 0o700)
	os.WriteFile(filepath.Join(cp, "mgmt", "mgmt.db"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(cp, backupManifestName), []byte(`{"v":1,"store":"sqlite","custody":"file","notIncluded":[]}`), 0o600)
	if err := cmdRestore([]string{cp, "--state-dir", dir, "--yes", "--json"}); cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "joined host") || !strings.Contains(cliText(err), "mgmt machine") {
		t.Fatalf("a control-plane backup on a joined host: %v", err)
	}
	up := filepath.Join(t.TempDir(), "up")
	os.MkdirAll(filepath.Join(up, "mgmt"), 0o700)
	if err := copyTree(filepath.Join(dir, "tw.json"), filepath.Join(up, "tw.json")); err != nil {
		t.Fatal(err)
	}
	if err := cmdRestore([]string{up, "--state-dir", dir, "--yes", "--json"}); cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "tw.json only") {
		t.Fatalf("a tw upgrade backup on a joined host: %v", err)
	}
	if more, _ := filepath.Glob(filepath.Join(dir, "backups", "*")); len(more) != len(kept) {
		t.Fatalf("a refused restore left something in backups/: %v", more)
	}

	// What an older tw wrote on a joined host: backup.json says "sqlite"
	// beside an empty mgmt/mgmt.db. Its tw.json makes it the host's backup.
	old := filepath.Join(t.TempDir(), "old")
	if err := copyTree(out, old); err != nil {
		t.Fatal(err)
	}
	m.Store, m.Custody = "sqlite", "file"
	b, _ = json.Marshal(m)
	os.WriteFile(filepath.Join(old, backupManifestName), b, 0o600)
	os.MkdirAll(filepath.Join(old, "mgmt"), 0o700)
	os.WriteFile(filepath.Join(old, "mgmt", "mgmt.db"), nil, 0o600)

	// The host's backups are refused on a control plane, and on a state dir
	// that isn't set up.
	for _, bk := range []string{out, old} {
		for _, cfg := range []Config{{Tailnet: "t.ts.net", HostID: "h1", CreatedAt: "x"}, {}} {
			mg := t.TempDir()
			if cfg.Tailnet != "" {
				if err := (&state{Dir: mg, Cfg: cfg}).save(); err != nil {
					t.Fatal(err)
				}
				os.MkdirAll(filepath.Join(mg, "mgmt"), 0o700)
			}
			err := cmdRestore([]string{bk, "--state-dir", mg, "--yes", "--json"})
			if cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "joined host's backup") {
				t.Fatalf("a joined host's backup %s on %+v: %v", bk, cfg, err)
			}
			if fileExists(filepath.Join(mg, "backups")) || fileExists(filepath.Join(mg, "hostd")) || fileExists(filepath.Join(mg, "mgmt", "mgmt.db")) {
				t.Fatalf("a refused restore changed the state dir %+v", cfg)
			}
		}
	}
	// On the joined host the older backup restores like a current one.
	jsonOut, err = captureStdout(t, func() error { return cmdRestore([]string{old, "--state-dir", dir, "--yes", "--json"}) })
	if err != nil || json.Unmarshal([]byte(jsonOut), &rv) != nil || rv["store"] != storeNone {
		t.Fatalf("tw restore of an older tw's joined-host backup: %v\n%s", err, jsonOut)
	}
	if n, meta := readDO(do); n != 1 || meta != "m1" || fileExists(filepath.Join(dir, "mgmt")) {
		t.Fatalf("after restoring the older backup: %d %q, mgmt/ %v", n, meta, fileExists(filepath.Join(dir, "mgmt")))
	}

	// A joined host with no Durable Objects yet: its backup has no hostd/,
	// and restoring it is a restore all the same.
	empty := t.TempDir()
	if err := (&state{Dir: empty, Cfg: Config{Mode: ModeJoined, HostID: "h-empty", CreatedAt: "x"}}).save(); err != nil {
		t.Fatal(err)
	}
	eb := filepath.Join(t.TempDir(), "eb")
	if _, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", empty, "--out", eb, "--json"}) }); err != nil {
		t.Fatalf("tw backup on an empty joined host: %v", err)
	}
	if _, err := captureStdout(t, func() error { return cmdRestore([]string{eb, "--state-dir", empty, "--yes", "--json"}) }); err != nil {
		t.Fatalf("tw restore on an empty joined host: %v", err)
	}
}
