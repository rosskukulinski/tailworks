package mgmt

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// StoreCheck is what CheckStore learned about the store at a DSN, for tw
// doctor's store_integrity row (cmd/tw/doctor_store.go).
type StoreCheck struct {
	Backend string // "sqlite" or "postgres"
	Took    time.Duration

	// SQLite: the integrity check OpenStore runs, here read-only.
	SQLite *SQLiteIntegrity
	// Postgres: a connection and a clock_timestamp() round trip.
	Postgres *PostgresProbe
}

// PostgresProbe is CheckStore's result for a Postgres store.
type PostgresProbe struct {
	Server string // host[:port]/database, no credentials
	// ClockOffset is the server clock minus this machine's at the probe.
	// Every replica's leases follow the server clock (ADR-028), and mgmt
	// stops trusting its own beyond MaxClockOffset.
	ClockOffset time.Duration
}

// CheckStore probes the store at dsn without migrating or writing it. For
// SQLite it is the integrity check OpenStore runs (sqlite_integrity.go),
// on a read-only connection so it works while mgmt serves; a damaged
// database is a *StoreCorruptError, a missing file fs.ErrNotExist. For
// Postgres, which has no equivalent check (the server guards its own
// pages), it is a connection and a clock_timestamp() round trip.
func CheckStore(ctx context.Context, dsn string) (StoreCheck, error) {
	start := time.Now()
	if isPostgresDSN(dsn) {
		p, err := probePostgres(ctx, dsn)
		return StoreCheck{Backend: "postgres", Took: time.Since(start), Postgres: p}, err
	}
	r, err := checkSQLiteIntegrity(ctx, strings.TrimPrefix(dsn, "sqlite:"))
	return StoreCheck{Backend: "sqlite", Took: time.Since(start), SQLite: &r}, err
}

func probePostgres(ctx context.Context, dsn string) (*PostgresProbe, error) {
	p := &PostgresProbe{Server: postgresServer(dsn)}
	s, err := openSQL(ctx, dsn)
	if err != nil {
		return p, err
	}
	defer s.db.Close()
	before := time.Now()
	var us int64
	if err := s.db.QueryRowContext(ctx, "SELECT (extract(epoch from clock_timestamp())*1000000)::bigint").Scan(&us); err != nil {
		return p, err
	}
	// The server read its clock about half a round trip after before.
	p.ClockOffset = time.UnixMicro(us).Sub(before.Add(time.Since(before) / 2))
	return p, nil
}

// postgresServer is the DSN's host[:port]/database, never its password.
func postgresServer(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return "postgres"
	}
	return u.Host + u.Path
}
