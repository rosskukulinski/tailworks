package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw doctor's store_integrity check (issue #907): mgmt's SQLite database
// passes the integrity check tw-mgmt runs on every open
// (mgmt/sqlite_integrity.go), here on a read-only connection so it runs
// next to a serving mgmt; on Postgres, which has no such check, that the
// server answers and how far its clock is from this machine's.

// doctorStoreTimeout bounds the check: SQLite reads the whole database.
const doctorStoreTimeout = 60 * time.Second

func doctorStoreIntegrity(s *state) (string, string, string) {
	switch {
	case s == nil || (!s.configured() && !s.remote()):
		return "skip", "tw up not run here", ""
	case s.remote():
		return "skip", "this machine is linked to " + s.Link.Endpoint + ": mgmt's store is on that host (run tw doctor there)", ""
	case s.Cfg.joined():
		return "skip", "host joined to mgmt " + s.Cfg.JoinMgmtURL + " (tw up --join): mgmt's store is on the mgmt machine", ""
	}
	dsn, err := s.Cfg.storeDSN(s.Dir)
	if err != nil {
		return "warn", "can't read mgmt's store DSN: " + err.Error(), "tw up --db-file names a file that must stay readable; tw-mgmt can't start without it either"
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorStoreTimeout)
	defer cancel()
	r, err := mgmt.CheckStore(ctx, dsn)
	if r.Backend == "postgres" {
		return doctorPostgresProbe(s, r, err)
	}
	size := humanBytes(r.SQLite.Bytes)
	var ce *mgmt.StoreCorruptError
	switch {
	case errors.As(err, &ce):
		return "fail", fmt.Sprintf("%s (%s) fails PRAGMA %s: %s", ce.Path, size, ce.Check, strings.Join(ce.Problems, "; ")),
			"tw-mgmt refuses to start on it (store_corrupt); copy the damaged mgmt.db aside, then tw down, tw restore <backup> --yes (your latest tw backup, or the one tw upgrade kept under " + filepath.Join(s.Dir, "backups") + "), tw up"
	case errors.Is(err, fs.ErrNotExist):
		return "skip", "no " + r.SQLite.Path + " yet: mgmt creates it on its first start", ""
	case errors.Is(err, context.DeadlineExceeded):
		return "warn", fmt.Sprintf("%s (%s): the check did not finish in %s", r.SQLite.Path, size, doctorStoreTimeout), "run it when the machine is idle: sqlite3 " + r.SQLite.Path + " 'PRAGMA quick_check'"
	case err != nil:
		return "warn", fmt.Sprintf("can't check %s: %s", r.SQLite.Path, err), ""
	}
	return "ok", fmt.Sprintf("%s (%s) passes PRAGMA %s, read-only, in %s", r.SQLite.Path, size, r.SQLite.Check, r.Took.Round(time.Millisecond)), ""
}

// doctorPostgresProbe reports CheckStore's connection and clock probe.
func doctorPostgresProbe(s *state, r mgmt.StoreCheck, err error) (string, string, string) {
	where := "tw.json (tw up --db)"
	if s.Cfg.DBFile != "" {
		where = s.Cfg.DBFile + " (tw up --db-file)"
	}
	if err != nil {
		return "fail", "postgres " + r.Postgres.Server + ": " + firstLine(err.Error()), "check the DSN in " + where + " and that the server accepts connections from this machine (docs/postgres.md); tw-mgmt can't start without it"
	}
	off := r.Postgres.ClockOffset
	d := fmt.Sprintf("postgres %s answers: clock_timestamp() round trip %s, server clock %+dms vs this machine (no integrity check: the server guards its own pages)",
		r.Postgres.Server, r.Took.Round(time.Millisecond), off.Milliseconds())
	if off.Abs() > mgmt.MaxClockOffset {
		return "warn", d + fmt.Sprintf("; past mgmt's %v limit: mgmt reports ok=false until it is fixed (leases follow the server clock)", mgmt.MaxClockOffset), "fix NTP on this machine or on the server"
	}
	return "ok", d, ""
}

var reStorePragma = regexp.MustCompile(`passes PRAGMA (\w+)`)

// storeIntegrityFact is the summary line's word for a passing check: the
// SQLite pragma that ran, or "postgres".
func storeIntegrityFact(detail string) string {
	if strings.HasPrefix(detail, "postgres ") {
		return "postgres"
	}
	return submatch(reStorePragma)(detail)
}
