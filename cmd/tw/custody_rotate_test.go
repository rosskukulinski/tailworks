package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestCustodyRotateCLI (issue #971): tw custody rotate refuses an entry it
// can't name and leaves the key alone; once that entry is moved aside, a
// dry run writes nothing, and the real run re-seals every entry under a
// new key that only a fresh open reads, while the custody mgmt had open
// (the old key) reads none and tw.json is untouched. A rotation left
// unfinished (custody.key.new beside the key) is what tw doctor fails on
// and the next run finishes. On setec custody there is nothing to rotate:
// the command says so and exits 0.
func TestCustodyRotateCLI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := &state{Dir: dir}
	s.Cfg.Tailnet = "t.ts.net"
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "mgmt"), 0o700)
	st, err := mgmt.OpenStore(ctx, filepath.Join(dir, "mgmt", "mgmt.db"))
	if err != nil {
		t.Fatal(err)
	}
	custodyDir := filepath.Join(dir, "mgmt", "custody")
	fc, err := mgmt.OpenFileCustody(custodyDir)
	if err != nil {
		t.Fatal(err)
	}
	const name = "tw/tn_a/notifications"
	const value = `{"webhook":"x"}`
	st.IndexCustodyName(ctx, name, "tn_a", 1)
	fc.Put(ctx, name, []byte(value))
	fc.Put(ctx, "tw/tn_a/o_gone/authkey", []byte("orphan"))
	st.Close()
	keyPath, newPath := mgmt.CustodyKeyPath(custodyDir), mgmt.CustodyNewKeyPath(custodyDir)
	oldKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		t.Helper()
		r, w, _ := os.Pipe()
		old := os.Stdout
		os.Stdout = w
		done := make(chan string)
		go func() { b, _ := io.ReadAll(r); done <- string(b) }()
		err := cmdCustody(append(append([]string{"rotate"}, args...), "--state-dir", dir))
		w.Close()
		os.Stdout = old
		return <-done, err
	}
	keyIs := func(want []byte) {
		t.Helper()
		got, err := os.ReadFile(keyPath)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("custody.key: %v", err)
		}
		if _, err := os.Stat(newPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("custody.key.new: %v", err)
		}
	}
	cfg := func() Config {
		t.Helper()
		s, err := openState(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s.Cfg
	}

	// Usage errors, and a state dir tw up never ran in.
	for _, bad := range [][]string{{"rotate", "--setec-url", "https://s"}, {"rotate", "--to", "setec"}, {"rotate", "now"}, {"spin"}} {
		if err := cmdCustody(append(bad, "--state-dir", dir)); err == nil || asCLIErr(err).Code != "bad_request" {
			t.Errorf("%v: %v", bad, err)
		}
	}
	if err := cmdCustody([]string{"rotate", "--state-dir", t.TempDir()}); err == nil || asCLIErr(err).Code != "not_up" {
		t.Errorf("not set up: %v", err)
	}

	// An entry nothing names: refused, nothing written.
	_, err = run()
	if err == nil || asCLIErr(err).Code != "custody_unmapped" {
		t.Fatalf("unmapped entry: %v", err)
	}
	keyIs(oldKey)
	lines := asCLIErr(err).Lines
	if len(lines) < 2 {
		t.Fatalf("no file listed: %v", lines)
	}
	orphan := strings.TrimSpace(lines[1])
	if err := os.Rename(filepath.Join(fc.SecretsDir(), orphan), filepath.Join(t.TempDir(), orphan)); err != nil {
		t.Fatal(err)
	}

	// A dry run writes nothing.
	out, err := run("--dry-run")
	if err != nil || !strings.Contains(out, "would re-seal 1 entries") || !strings.Contains(out, "dry run: nothing written") {
		t.Fatalf("dry run: %q %v", out, err)
	}
	keyIs(oldKey)
	if v, err := fc.Get(ctx, name); err != nil || string(v) != value {
		t.Fatalf("after the dry run: %q %v", v, err)
	}

	// The rotation: a new key reads the entry, the old one doesn't.
	out, err = run()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"re-sealed 1 entries under a new key", "1 entries read back under the new key", keyPath + " replaced", "backups from before", "next: tw up"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	newKey, err := os.ReadFile(keyPath)
	if err != nil || bytes.Equal(newKey, oldKey) {
		t.Fatalf("custody.key after the rotation: %v", err)
	}
	keyIs(newKey)
	nfc, err := mgmt.OpenFileCustody(custodyDir)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := nfc.Get(ctx, name); err != nil || string(v) != value {
		t.Fatalf("under the new key: %q %v", v, err)
	}
	if _, err := fc.Get(ctx, name); err == nil || errors.Is(err, mgmt.ErrNotFound) {
		t.Fatalf("the old key still reads the entry: %v", err)
	}
	if c := cfg(); c.Custody != "" {
		t.Fatalf("tw.json changed: %+v", c)
	}
	// The rotation is in the mgmt audit chain, as counts.
	st, err = mgmt.OpenStore(ctx, filepath.Join(dir, "mgmt", "mgmt.db"))
	if err != nil {
		t.Fatal(err)
	}
	recs, err := st.ListAudit(ctx, mgmt.AuditFilter{Chain: "mgmt", Kinds: []string{"custody_rotate"}})
	st.Close()
	if err != nil || len(recs) != 1 || !strings.Contains(string(recs[0].Detail), `"resealed":1`) || strings.Contains(string(recs[0].Raw), "webhook") {
		t.Fatalf("custody_rotate record: %v %v", recs, err)
	}

	// Interrupted before anything was re-sealed: the new key is beside
	// the old one. tw-mgmt refuses to open custody, tw doctor fails the
	// check, and the next run finishes the rotation.
	stray := make([]byte, 32)
	rand.Read(stray)
	if err := os.WriteFile(newPath, stray, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgmt.OpenFileCustody(custodyDir); !errors.Is(err, mgmt.ErrCustodyRotationIncomplete) {
		t.Fatalf("OpenFileCustody with custody.key.new: %v", err)
	}
	if status, d, fix := custodyKeyCheck(custodyDir, dir, time.Now()); status != "fail" || !strings.Contains(d, "rotation was interrupted") || !strings.Contains(fix, "tw custody rotate --state-dir "+dir) {
		t.Fatalf("doctor on an interrupted rotation: %s %q fix=%q", status, d, fix)
	}
	out, err = run()
	if err != nil || !strings.Contains(out, "(0 already were: an earlier run was interrupted)") {
		t.Fatalf("resumed run: %q %v", out, err)
	}
	keyIs(stray) // the key the interrupted run had written is the key now
	if _, err := nfc.Get(ctx, name); err == nil {
		t.Fatal("the retired key still reads the entry")
	}
	nfc2, err := mgmt.OpenFileCustody(custodyDir)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := nfc2.Get(ctx, name); err != nil || string(v) != value {
		t.Fatalf("after the resumed run: %q %v", v, err)
	}
	if status, _, _ := custodyKeyCheck(custodyDir, dir, time.Now()); status != "ok" {
		t.Fatalf("doctor after the rotation: %s", status)
	}

	// Setec custody: nothing here to rotate; exit 0, nothing touched.
	s2, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s2.Cfg.Custody, s2.Cfg.SetecURL = "setec", "https://secrets.example.ts.net"
	if err := s2.save(); err != nil {
		t.Fatal(err)
	}
	out, err = run()
	if err != nil || !strings.Contains(out, "setec (https://secrets.example.ts.net): no custody key on this machine, nothing to rotate") {
		t.Fatalf("setec: %q %v", out, err)
	}
	keyIs(stray)
}
