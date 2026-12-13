package mgmt

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"modernc.org/sqlite"
)

// SQLite integrity (issue #907). OpenStore checked the schema but not the
// file: a damaged mgmt.db (a bad disk, a truncated copy, a restore from a
// partial backup) opened fine and failed at the first read or write that
// touched the bad page, with SQLite's "database disk image is malformed"
// and no hint of what to do. Now every open runs SQLite's own check first
// and refuses the store with store_corrupt, which names the problems and
// the way back (restore a backup). tw doctor runs the same check on a
// read-only connection (store_integrity, cmd/tw/doctor_store.go), so it
// also works while tailworks runs. Postgres has no equivalent: the server
// guards its own pages; CheckStore probes it instead (storecheck.go).

// sqliteIntegrityCheckMax is the database size (with its -wal) up to
// which the check is PRAGMA integrity_check, which reads every page and
// also compares every index entry with its table row. Above it, PRAGMA
// quick_check: it still reads every page and finds a malformed one, but
// skips the index comparison, so a big store stays a bounded cost on each
// start. limits.md cites this constant.
const sqliteIntegrityCheckMax = 64 << 20

// sqliteIntegrityMaxProblems caps the lines SQLite reports (its default is
// 100); the error keeps them all.
const sqliteIntegrityMaxProblems = 10

// SQLite primary result codes (https://www.sqlite.org/rescode.html) that
// mean the file itself is damaged.
const (
	sqliteCorrupt = 11 // SQLITE_CORRUPT: the database disk image is malformed
	sqliteNotADB  = 26 // SQLITE_NOTADB: the file is not a database
)

// StoreCorruptError: a SQLite store failed its integrity check, so it was
// not opened (store_corrupt in docs/errors.md).
type StoreCorruptError struct {
	Path     string
	Check    string   // "integrity_check" or "quick_check"
	Problems []string // what SQLite reported, at most sqliteIntegrityMaxProblems lines
}

func (e *StoreCorruptError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "store_corrupt: SQLite database %s fails PRAGMA %s", e.Path, e.Check)
	for i, p := range e.Problems {
		if i == 3 {
			fmt.Fprintf(&b, "; +%d more", len(e.Problems)-i)
			break
		}
		sep := "; "
		if i == 0 {
			sep = ": "
		}
		b.WriteString(sep + p)
	}
	b.WriteString("; restore a backup: tw down, tw restore <backup> --yes, tw up (" + DocBase + "store_corrupt)")
	return b.String()
}

// sqliteIntegrityPragma picks the check for a database of size bytes.
func sqliteIntegrityPragma(size int64) string {
	if size > sqliteIntegrityCheckMax {
		return "quick_check"
	}
	return "integrity_check"
}

// sqliteFileSize is the database file with its -wal: pages not yet
// checkpointed are checked too.
func sqliteFileSize(path string) int64 {
	var n int64
	for _, p := range []string{path, path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// sqliteIntegrity runs the check on db, the SQLite database at path, and
// returns which check ran. A damaged database is a *StoreCorruptError,
// whether the pragma reported problems or SQLite refused the file.
func sqliteIntegrity(ctx context.Context, db *sql.DB, path string) (check string, err error) {
	check = sqliteIntegrityPragma(sqliteFileSize(path))
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA %s(%d)", check, sqliteIntegrityMaxProblems))
	if err != nil {
		return check, sqliteCorruptErr(path, check, err)
	}
	defer rows.Close()
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return check, sqliteCorruptErr(path, check, err)
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := rows.Err(); err != nil {
		return check, sqliteCorruptErr(path, check, err)
	}
	if len(problems) > 0 {
		return check, &StoreCorruptError{Path: path, Check: check, Problems: problems}
	}
	return check, nil
}

// sqliteCorruptErr turns SQLite's own verdicts on a damaged file
// (SQLITE_CORRUPT, SQLITE_NOTADB) into a *StoreCorruptError; any other
// error (a lock, a missing file) is returned as it is.
func sqliteCorruptErr(path, check string, err error) error {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case sqliteCorrupt, sqliteNotADB:
			return &StoreCorruptError{Path: path, Check: check, Problems: []string{err.Error()}}
		}
	}
	return err
}

// sqliteIntegrityOnOpen is openSQL's check of a SQLite store, before
// anything reads or migrates it.
func (s *SQLStore) sqliteIntegrityOnOpen(ctx context.Context, path string) error {
	_, err := sqliteIntegrity(ctx, s.db, path)
	return err
}

// SQLiteIntegrity is CheckStore's result for a SQLite store.
type SQLiteIntegrity struct {
	Path  string
	Bytes int64  // the database file with its -wal
	Check string // "integrity_check" or "quick_check" (sqliteIntegrityCheckMax)
}

// checkSQLiteIntegrity opens the database at path read-only (mode=ro:
// SQLite creates nothing and a serving mgmt is not disturbed) and runs the
// check OpenStore would. A missing file is fs.ErrNotExist.
func checkSQLiteIntegrity(ctx context.Context, path string) (SQLiteIntegrity, error) {
	r := SQLiteIntegrity{Path: path}
	if _, err := os.Stat(path); err != nil {
		return r, err
	}
	r.Bytes = sqliteFileSize(path)
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return r, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	r.Check, err = sqliteIntegrity(ctx, db, path)
	return r, err
}
