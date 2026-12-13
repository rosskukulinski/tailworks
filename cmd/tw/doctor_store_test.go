package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// writeStore creates a migrated SQLite store at <dir>/mgmt/mgmt.db and
// closes it, so the file is complete.
func writeStore(t *testing.T, dir string) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(dir, "mgmt", "mgmt.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := mgmt.OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTenant(ctx, mgmt.Tenant{ID: "tn_x", Tailnet: "t.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// smashTable overwrites the root page of table in the SQLite file at path
// with bytes no b-tree page starts with.
func smashTable(t *testing.T, path, table string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path) // the driver mgmt registers
	if err != nil {
		t.Fatal(err)
	}
	var root, pageSize int64
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name=?", table).Scan(&root); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	db.Close()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(bytes.Repeat([]byte{0xA5}, int(pageSize)), (root-1)*pageSize); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// TestDoctorStoreIntegrity (issue #907): the store_integrity row passes a
// healthy mgmt.db read-only, fails a damaged one with the way back, and
// skips where there is no store to check.
func TestDoctorStoreIntegrity(t *testing.T) {
	t.Parallel()
	if st, _, _ := doctorStoreIntegrity(nil); st != "skip" {
		t.Fatalf("nil state: %s", st)
	}
	if st, d, _ := doctorStoreIntegrity(&state{Dir: t.TempDir()}); st != "skip" || d != "tw up not run here" {
		t.Fatalf("unconfigured: %s %q", st, d)
	}
	remote := &state{Dir: t.TempDir(), Link: &Link{Endpoint: "mgmt.t.ts.net"}}
	if st, d, _ := doctorStoreIntegrity(remote); st != "skip" || !strings.Contains(d, "linked to mgmt.t.ts.net") {
		t.Fatalf("remote: %s %q", st, d)
	}
	joined := &state{Dir: t.TempDir(), Cfg: Config{Mode: ModeJoined, JoinMgmtURL: "https://mgmt.t.ts.net"}}
	if st, d, _ := doctorStoreIntegrity(joined); st != "skip" || !strings.Contains(d, "store is on the mgmt machine") {
		t.Fatalf("joined: %s %q", st, d)
	}

	dir := t.TempDir()
	s := &state{Dir: dir, Cfg: Config{Tailnet: "t.ts.net", HostID: "h1"}}
	if st, d, _ := doctorStoreIntegrity(s); st != "skip" || !strings.Contains(d, "mgmt.db yet") {
		t.Fatalf("no store yet: %s %q", st, d)
	}
	path := writeStore(t, dir)
	st, d, fix := doctorStoreIntegrity(s)
	if st != "ok" || !strings.Contains(d, path+" (") || !strings.Contains(d, "passes PRAGMA integrity_check, read-only") || fix != "" {
		t.Fatalf("healthy store: %s %q fix=%q", st, d, fix)
	}
	if m := metaOf("store_integrity"); m.group != "Storage" || m.fact(d) != "integrity_check" {
		t.Fatalf("meta: group %q fact %q", m.group, m.fact(d))
	}
	if storeIntegrityFact("postgres db.t.ts.net:5432/tw answers: clock_timestamp() round trip 2ms") != "postgres" {
		t.Fatal("postgres fact")
	}

	// A damaged copy (the original stays intact): fail, pointing at tw restore.
	bad := &state{Dir: t.TempDir(), Cfg: s.Cfg}
	badPath := filepath.Join(bad.Dir, "mgmt", "mgmt.db")
	if err := os.MkdirAll(filepath.Dir(badPath), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	smashTable(t, badPath, "tenants")
	st, d, fix = doctorStoreIntegrity(bad)
	if st != "fail" || !strings.Contains(d, badPath+" (") || !strings.Contains(d, "fails PRAGMA integrity_check: ") {
		t.Fatalf("damaged store: %s %q", st, d)
	}
	for _, want := range []string{"store_corrupt", "tw down, tw restore <backup> --yes", filepath.Join(bad.Dir, "backups"), "tw up"} {
		if !strings.Contains(fix, want) {
			t.Errorf("fix %q lacks %q", fix, want)
		}
	}
	if _, err := mgmt.OpenStore(context.Background(), badPath); err == nil || !strings.Contains(err.Error(), "store_corrupt") {
		t.Fatalf("mgmt would start on it: %v", err)
	}
	// The original is untouched and still passes.
	if st, _, _ := doctorStoreIntegrity(s); st != "ok" {
		t.Fatalf("original after the copy was damaged: %s", st)
	}
}

// TestDoctorStoreIntegrityPostgres (make test-pg): a Postgres store gets
// the connection and clock probe, with no credential in the detail.
func TestDoctorStoreIntegrityPostgres(t *testing.T) {
	dsn := os.Getenv("TW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TW_TEST_POSTGRES_DSN not set (make test-pg)")
	}
	s := &state{Dir: t.TempDir(), Cfg: Config{Tailnet: "t.ts.net", HostID: "h1", DB: dsn}}
	st, d, fix := doctorStoreIntegrity(s)
	if st != "ok" || !strings.HasPrefix(d, "postgres ") || !strings.Contains(d, "clock_timestamp() round trip") || fix != "" {
		t.Fatalf("postgres: %s %q fix=%q", st, d, fix)
	}
	if strings.Contains(d, "twtest") || strings.Contains(d, "@") {
		t.Fatalf("detail leaks the DSN's credentials: %q", d)
	}
	s.Cfg.DB = "postgres://u:secret@127.0.0.1:1/db?sslmode=disable&connect_timeout=2"
	st, d, fix = doctorStoreIntegrity(s)
	if st != "fail" || !strings.HasPrefix(d, "postgres 127.0.0.1:1/db: ") || strings.Contains(d, "secret") || !strings.Contains(fix, "tw.json (tw up --db)") {
		t.Fatalf("unreachable postgres: %s %q fix=%q", st, d, fix)
	}
}
