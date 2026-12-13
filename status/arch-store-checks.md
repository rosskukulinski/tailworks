Last update: 2026-12-12 19:11 PT. Issues #906 and #907 (audit 2026-12, architecture workstream): compile-time assertions for every optional store capability plus a start-up log and a source-scan test; SQLite integrity check on open with `store_corrupt`, `tw doctor` `store_integrity`.

# Store checks (branch `arch-store-checks`)

Closes #906 (`Store` capabilities discovered by runtime type assertions;
nothing checked `*SQLStore` satisfies them) and #907 (SQLite store: no
integrity check on open or in `tw doctor`).

## What's built

### #906: store capabilities (`mgmt/store_caps.go`)

- One `var _ <iface> = (*SQLStore)(nil)` per optional interface, 25 in
  all (the issue counted 21 from `m.store.(…)` sites; the scan also found
  `custodyIndexStore`, `tenantPurgeStore` and `StoreClock` asserted on a
  `Store` parameter, and two anonymous interfaces). A renamed or mistyped
  `*SQLStore` method now fails compilation.
- The two anonymous assertions got names, next to their use:
  `hostCordonStore` (`hostops.go`, `SetHostCordon`) and
  `schemaStatusStore` (`versions.go`, `SchemaStatus`).
- The four assertions that already existed, scattered in
  `sqlstore_upgrades.go`, `sqlstore_publicnames.go`, `warmstore.go` and
  `sqlstore_deployhistory.go`, moved into the one block, so the list has a
  single home.
- `storeCapabilities` lists the same interfaces as `reflect.Type`s;
  `missingStoreCapabilities(st)` reports what a store lacks.
  `Mgmt.Start` logs it once (`store capabilities complete` at Info, or a
  Warn naming the missing ones: each is a feature silently off). One line
  in `service.go`.
- Tests (`mgmt/store_caps_test.go`):
  - `TestStoreImplementsAll`: the configured store (SQLite; Postgres under
    `make test-pg`) implements every capability; a wrapper that embeds the
    `Store` interface is reported as lacking all of them; one that embeds
    `*SQLStore` (like `fakeClockStore`) lacks none.
  - `TestStoreCapabilitiesListed`: parses the package source and fails on
    a type assertion to a package-level interface that isn't listed (or
    exempt: `ServiceAPI`, `Store`), on a listed interface nothing asserts
    any more, and on an anonymous interface asserted on `.store`.
- Step 3 of the issue (fold the stable capabilities into `Store`) is not
  done, as the issue's "done when" scopes it to steps 1–2.

### #907: SQLite integrity (`mgmt/sqlite_integrity.go`, `mgmt/storecheck.go`, `cmd/tw/doctor_store.go`)

- `openSQL` runs SQLite's check on every SQLite open, before the ping and
  the migrations (4 lines in `sqlstore.go`): `PRAGMA integrity_check` when
  the database (with its `-wal`) is up to 64 MiB, `PRAGMA quick_check`
  above. Both read every page and find a malformed one; `integrity_check`
  also compares every index entry with its table row, which is the part
  that doesn't scale, so the big-store path skips it and stays a bounded
  cost on start. `sqliteIntegrityCheckMax` is cited in `docs/limits.md`.
- A failure is a `*StoreCorruptError`, whose message starts
  `store_corrupt: SQLite database <path> fails PRAGMA <check>: …`, lists
  up to three of SQLite's lines (`+N more`), and ends with the way back
  (`tw down, tw restore <backup> --yes, tw up`) and the catalog URL.
  SQLite's own verdicts on a damaged file (`SQLITE_CORRUPT`,
  `SQLITE_NOTADB`, "file is not a database") map to the same error.
  tw-mgmt refuses to start on it (`store: store_corrupt: …` on stderr and
  in mgmt's start-error file); `tw restore` refuses a backup that fails
  it, since `RestoreFenceDSN` opens through the same path.
- `mgmt.CheckStore(ctx, dsn)` is the doctor's entry point: for SQLite, the
  same check on a `mode=ro` connection (SQLite creates nothing; it runs
  next to a serving mgmt; a missing file is `fs.ErrNotExist`, not a new
  empty database); for Postgres, which has no equivalent, `openSQL` plus a
  `clock_timestamp()` round trip, reporting the server clock's offset
  (never the DSN's password: `Server` is `host[:port]/db`).
- `tw doctor` row `store_integrity` (group Storage, label "store"):
  `ok` "<path> (<size>) passes PRAGMA integrity_check, read-only, in 3ms";
  `fail` with SQLite's lines and the restore steps; `skip` when `tw up`
  hasn't run, on a linked machine, on a joined host, or before mgmt's
  first start created `mgmt.db`; `warn` if the check doesn't finish in
  60 s or the file can't be opened. Postgres: `ok` with round trip and
  offset, `warn` past `mgmt.MaxClockOffset`, `fail` when unreachable.
- Docs: `docs/errors.md` `### store_corrupt` (When/Fix), two rows in
  `docs/limits.md`, `changes/arch-store-checks.md`. No help text changed,
  so `docs/cli.md` is unchanged (`TestCLIReferenceUpToDate` passes).

## Tests

All run from this worktree on master `de001b97` + this branch.

- `go test -count=1 -run 'TestStoreImplementsAll|TestStoreCapabilitiesListed|TestOpenStoreRefuses|TestCheckStore|TestSQLiteIntegrityPragma' ./mgmt/ -v`:
  PASS (`TestCheckStorePostgres` skips without `TW_TEST_POSTGRES_DSN`).
  `TestOpenStoreRefusesCorruptSQLite` copies a migrated `mgmt.db`,
  overwrites the `tenants` root page in the copy with `0xA5` bytes, and
  sees `*StoreCorruptError` from `OpenStore`, `RestoreFenceDSN` and
  `CheckStore`, while the original still opens.
  `TestOpenStoreRefusesNotADatabase` does the same with a garbage file.
  `TestCheckStoreSQLite` checks the read-only path changes nothing, can't
  write, runs next to a writer, and doesn't create a missing file.
- `go test -count=1 -run 'TestDoctorStoreIntegrity|TestDoctorChecksHaveGroups|TestDocRefCheckErrorCodes|TestCLIReferenceUpToDate|TestDoctorSummary' ./cmd/tw/ -v`: PASS.
- `go test -count=1 -run TestLimitsDocCitations ./docs/`: PASS (224 citations, 206 with a value checked).
- `go test -count=1 ./mgmt/...`: `ok mgmt 18.906s`, `ok mgmt/api/v1 0.511s`, `ok mgmt/ui 0.451s`.
- `go test -count=1 ./cmd/tw/...`: `ok cmd/tw 40.735s`.
- `go build ./...`: ok.
- `make test-pg` (Postgres 17 in OrbStack): `ok mgmt 85.138s`, 112 tests pass, 0 fail, among them `TestStoreImplementsAll/postgres`, `TestCheckStorePostgres` and the SQLite integrity tests.
- `TW_TEST_POSTGRES_DSN=… go test -count=1 -run 'TestDoctorStoreIntegrityPostgres|TestDoctorStoreIntegrity$' ./cmd/tw/ -v` against a throwaway `postgres:17-alpine` container (test-pg only runs `./mgmt/`): PASS; the row reports the probe without the DSN's password and fails with the fix on an unreachable server.
- `make lint`: passes (`check-secrets: ok`, exit 0). The first run failed in staticcheck on the new test (SA1019: `go/parser.ParseDir` is deprecated since Go 1.25), fixed by listing the directory and `parser.ParseFile` per file; the second hit a staticcheck cache race with another run on the machine (`failed loading result: open …/Caches/staticcheck/…: no such file or directory`), so the passing run used a private `STATICCHECK_CACHE`.
- The full `make test` was left to CI (other branches were building on
  this machine).

## Findings and decisions

- `integrity_check` vs `quick_check`: both are a full read of the file;
  only the index comparison in `integrity_check` is super-linear. The
  64 MiB cut-off keeps a small `mgmt.db` (the common case) on the thorough
  check and a journal-heavy multi-GiB store on the fast one. Either way a
  start now reads the whole database once; on a large store that is
  seconds, not minutes, and the alternative was serving pages that fail
  later. Worth revisiting only if a start-time budget appears.
- The doctor's read-only connection on a WAL database may create `-shm`
  (and an empty `-wal`) next to `mgmt.db` when none exist, which SQLite
  needs for read-only WAL access; they are harmless and mgmt reuses them.
  `immutable=1` was rejected: it would read inconsistent pages next to a
  serving mgmt and could report false corruption.
- `TestStoreCapabilitiesListed` is an AST scan rather than a type-checked
  one (`go/packages` is only an indirect dependency): it treats every
  assertion to a package-level interface as a capability unless exempt,
  so a future non-store assertion needs one line in the exempt map. The
  failure message says so.

## Gaps and next steps

- #906 step 3 (fold the stable capabilities into `Store`) is a separate,
  larger change: 25 interfaces, ~50 call sites, each with a "not
  supported" branch to delete.
- Postgres has no page-level check tailworks can run; the doctor row is
  reachability and clock only, as the issue specified.
