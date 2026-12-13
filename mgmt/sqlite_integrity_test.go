package mgmt

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newClosedStore creates a migrated SQLite store at <dir>/mgmt.db with a
// tenant in it and closes it, so the file is complete (no -wal) and can
// be copied.
func newClosedStore(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mgmt.db")
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTenant(ctx, Tenant{ID: "tn_x", Tailnet: "t.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		t.Fatalf("%s-wal left behind after Close", path)
	}
	return path
}

// corruptCopy copies the SQLite file at src to dst and overwrites the
// root page of table in the copy with garbage: a page whose type byte is
// not a b-tree page's, which quick_check and integrity_check both report.
func corruptCopy(t *testing.T, src, dst, table string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+dst)
	if err != nil {
		t.Fatal(err)
	}
	var root, pageSize int64
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name=?", table).Scan(&root); err != nil {
		t.Fatalf("rootpage of %s: %v", table, err)
	}
	if err := db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	db.Close()
	f, err := os.OpenFile(dst, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(bytes.Repeat([]byte{0xA5}, int(pageSize)), (root-1)*pageSize); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// TestOpenStoreRefusesCorruptSQLite (issue #907): a damaged page in
// mgmt.db is refused at open with store_corrupt, naming the problem and
// the way back, rather than failing at the first query that reaches it.
// The pristine original still opens, so the check passes a healthy store.
func TestOpenStoreRefusesCorruptSQLite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	good := newClosedStore(t)
	bad := filepath.Join(t.TempDir(), "mgmt.db")
	corruptCopy(t, good, bad, "tenants")

	_, err := OpenStore(ctx, bad)
	var ce *StoreCorruptError
	if !errors.As(err, &ce) {
		t.Fatalf("OpenStore(corrupt) = %v, want *StoreCorruptError", err)
	}
	if ce.Path != bad || ce.Check != "integrity_check" || len(ce.Problems) == 0 {
		t.Fatalf("StoreCorruptError = %+v", ce)
	}
	for _, want := range []string{"store_corrupt: ", bad, "PRAGMA integrity_check", "tw restore <backup> --yes", DocBase + "store_corrupt"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	// The restore fence (tw restore) refuses the same file.
	if _, err := RestoreFenceDSN(ctx, bad); !errors.As(err, &ce) {
		t.Fatalf("RestoreFenceDSN(corrupt) = %v, want *StoreCorruptError", err)
	}
	// tw doctor's read-only check sees the same problems.
	r, err := CheckStore(ctx, bad)
	if !errors.As(err, &ce) || r.Backend != "sqlite" || r.SQLite.Check != "integrity_check" || r.SQLite.Bytes == 0 {
		t.Fatalf("CheckStore(corrupt) = %+v, %v", r, err)
	}

	s, err := OpenStore(ctx, good)
	if err != nil {
		t.Fatalf("OpenStore(good) = %v", err)
	}
	s.Close()
}

// TestOpenStoreRefusesNotADatabase: a file that is not SQLite at all (a
// garbage header) is store_corrupt too, with SQLite's own verdict.
func TestOpenStoreRefusesNotADatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mgmt.db")
	if err := os.WriteFile(path, bytes.Repeat([]byte("not a database. "), 512), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := OpenStore(ctx, path)
	var ce *StoreCorruptError
	if !errors.As(err, &ce) || len(ce.Problems) != 1 || !strings.Contains(ce.Problems[0], "not a database") {
		t.Fatalf("OpenStore(garbage) = %v (%+v), want store_corrupt with SQLite's verdict", err, ce)
	}
	if _, err := CheckStore(ctx, path); !errors.As(err, &ce) {
		t.Fatalf("CheckStore(garbage) = %v, want *StoreCorruptError", err)
	}
}

// TestCheckStoreSQLite: the read-only check passes a healthy store, does
// not change the file, can't write, and reports a missing file as such
// (without creating it, unlike OpenStore).
func TestCheckStoreSQLite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := newClosedStore(t)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckStore(ctx, path)
	if err != nil || r.Backend != "sqlite" || r.SQLite.Check != "integrity_check" || r.SQLite.Bytes != before.Size() || r.SQLite.Path != path {
		t.Fatalf("CheckStore = %+v, %v", r, err)
	}
	if r2, err := CheckStore(ctx, "sqlite:"+path); err != nil || r2.SQLite.Path != path {
		t.Fatalf("CheckStore(sqlite: prefix) = %+v, %v", r2, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the read-only check changed %s: %d bytes %v -> %d bytes %v", path, before.Size(), before.ModTime(), after.Size(), after.ModTime())
	}
	// The connection the check uses is read-only.
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "DELETE FROM tenants"); err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Fatalf("write on the mode=ro connection: %v, want a readonly database error", err)
	}
	// While a writer holds the store open (a serving mgmt), the check still runs.
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateTenant(ctx, Tenant{ID: "tn_y", Tailnet: "t.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if r, err := CheckStore(ctx, path); err != nil || r.SQLite.Check != "integrity_check" {
		t.Fatalf("CheckStore next to a writer = %+v, %v", r, err)
	}

	missing := filepath.Join(t.TempDir(), "none.db")
	if _, err := CheckStore(ctx, missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("CheckStore(missing) = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatalf("CheckStore created %s", missing)
	}
}

// TestSQLiteIntegrityPragma: integrity_check up to sqliteIntegrityCheckMax
// (it also compares indexes with their tables), quick_check above.
func TestSQLiteIntegrityPragma(t *testing.T) {
	t.Parallel()
	for size, want := range map[int64]string{0: "integrity_check", sqliteIntegrityCheckMax: "integrity_check", sqliteIntegrityCheckMax + 1: "quick_check", 10 << 30: "quick_check"} {
		if got := sqliteIntegrityPragma(size); got != want {
			t.Errorf("sqliteIntegrityPragma(%d) = %s, want %s", size, got, want)
		}
	}
	e := &StoreCorruptError{Path: "/x/mgmt.db", Check: "quick_check", Problems: []string{"p1", "p2", "p3", "p4", "p5"}}
	if got := e.Error(); !strings.Contains(got, "fails PRAGMA quick_check: p1; p2; p3; +2 more; restore a backup") {
		t.Errorf("Error() = %q", got)
	}
}

// TestCheckStorePostgres (make test-pg): on Postgres the row is a
// connection and a clock probe; a bad DSN fails without a password in it.
func TestCheckStorePostgres(t *testing.T) {
	dsn := os.Getenv("TW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TW_TEST_POSTGRES_DSN not set (make test-pg)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := CheckStore(ctx, dsn)
	if err != nil || r.Backend != "postgres" || r.Postgres == nil {
		t.Fatalf("CheckStore(postgres) = %+v, %v", r, err)
	}
	if r.Postgres.ClockOffset.Abs() > MaxClockOffset {
		t.Fatalf("clock offset %v: the test Postgres is on this machine", r.Postgres.ClockOffset)
	}
	if strings.Contains(r.Postgres.Server, "@") || strings.Contains(r.Postgres.Server, "twtest") {
		t.Fatalf("Server %q leaks credentials", r.Postgres.Server)
	}
	bad := "postgres://user:secret@127.0.0.1:1/db?sslmode=disable&connect_timeout=2"
	r, err = CheckStore(ctx, bad)
	if err == nil || r.Backend != "postgres" || r.Postgres.Server != "127.0.0.1:1/db" {
		t.Fatalf("CheckStore(unreachable) = %+v, %v", r, err)
	}
}
