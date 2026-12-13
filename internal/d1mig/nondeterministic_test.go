package d1mig

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// NonDeterministic finds what a journal rebuild evaluates again (#915),
// and nothing else: not a type name, a column, a literal or a comment.
func TestNonDeterministic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sql  string
		want []string
	}{
		{"CURRENT_TIMESTAMP default; DATE, TIME and DATETIME are type names here",
			"CREATE TABLE a (id INTEGER PRIMARY KEY, created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL, d DATE, t TIME, dt DATETIME)",
			[]string{"CURRENT_TIMESTAMP"}},
		{"lower case, odd spacing, each once",
			"insert into a (x, y, z) values (random(), Random ( ), randomblob(16)); update a set x = current_timestamp, y = CURRENT_DATE, z = current_time",
			[]string{"random()", "randomblob()", "CURRENT_TIMESTAMP", "CURRENT_DATE", "CURRENT_TIME"}},
		{"date functions on 'now' or with no argument",
			"CREATE TABLE b (ts TEXT DEFAULT (datetime('now')), u INTEGER DEFAULT (unixepoch()), s TEXT DEFAULT (strftime('%s', 'NOW')), j REAL DEFAULT (julianday( )))",
			[]string{"datetime('now')", "unixepoch()", "strftime('now')", "julianday()"}},
		{"deterministic: date functions on a column, a column named random, quoted identifiers, a literal, comments",
			"SELECT datetime(created_at, 'localtime'), date(d), t.random, \"random()\", [CURRENT_TIMESTAMP], `datetime('now')`, 'CURRENT_TIMESTAMP', 'it''s now' FROM t -- random()\n/* CURRENT_TIMESTAMP */ WHERE x = 'now'",
			nil},
		{"a call nested in a date function's arguments is found too",
			"SELECT datetime(random(), 'unixepoch')",
			[]string{"random()"}},
		{"unterminated quote stops the scan without a finding",
			"SELECT 'random() CURRENT_TIMESTAMP",
			nil},
		{"wrangler's own migrations table is the platform's business, but its DDL counts like any other",
			"CREATE TABLE IF NOT EXISTS d1_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)",
			[]string{"CURRENT_TIMESTAMP"}},
	} {
		if got := NonDeterministic(tc.sql); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n%s\ngot  %q\nwant %q", tc.name, tc.sql, got, tc.want)
		}
	}
}

// ScanNonDeterministic reports per migration, in name order, only the
// migrations that use such SQL; a missing dir has none.
func TestScanNonDeterministic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, sql string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("0001_users.sql", "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT);\nINSERT INTO users (name) VALUES ('a');")
	write("0002_stamps.sql", "ALTER TABLE users ADD COLUMN created_at TEXT DEFAULT CURRENT_TIMESTAMP;\n-- random() in a comment doesn't count\nINSERT INTO users (id) VALUES (random());\nUPDATE users SET name = random();")
	write("0003_now.sql", "CREATE TABLE seen (at TEXT DEFAULT (datetime('now')));")
	write("notes.txt", "random()") // not a migration
	got, err := ScanNonDeterministic(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{Migration: "0002_stamps.sql", Uses: []string{"CURRENT_TIMESTAMP", "random()"}},
		{Migration: "0003_now.sql", Uses: []string{"datetime('now')"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got, err := ScanNonDeterministic(filepath.Join(dir, "missing")); err != nil || got != nil {
		t.Fatalf("missing dir: %+v, %v", got, err)
	}
}
