# fix-kvwire-fold-998

Last update: 2026-12-12 22:44 PT. `kvwire.Fold` skips and counts entries whose key or metadata KV refuses; hostd checks kv appends at its host API (issue #998, options 1 and 3 of the maintainer's decision).

## What changed

- `internal/kvwire/kvwire.go`: `CheckEntry(data []byte) error`, the one
  check both journal gates call: `Decode`, then `CheckKey` and
  `CheckMetadata` on the header (errors `kvwire: key: …`,
  `kvwire: metadata: …`; a non-entry gets `Decode`'s error). `Fold` now
  returns `(items, unreadable, err)`: an entry whose header fails those
  checks is left out and counted, put or delete; an entry that is not a
  v1 entry still fails the fold. `Decode` is unchanged.
- `mgmt/stores_kvcheck.go` (#1052): `checkStoreEntries` calls
  `kvwire.CheckEntry` instead of `kvwire.Decode`, one for one, so the
  journal API (appends and the `append` phase of a rebuild) refuses such
  an entry from a host or an admin with `400 bad_request`,
  `entries[<i>]: kvwire: key: …`.
- `mgmt/kv.go`: `kvFold` returns the count; `KVKeyPage.Unreadable`
  (`unreadable`, omitted when 0) carries it on every page of `ListKV`
  (the whole namespace's count, independent of prefix and cursor).
- `api/openapi.yaml`: `KVKeyPage.unreadable` (integer, optional);
  `make api` regenerated `mgmt/api/v1/api.gen.go` and
  `docs/contracts/mgmt-api.md` (the client is not generated for this
  operation).
- `hostd/storekvcheck.go` (new): `checkStoreAppend(kind, entries)`;
  `hostd/stores.go` calls it once in the `append` case, before the
  request reaches mgmt, answering `400 bad_request` with the same message
  as mgmt. Other kinds pass untouched. The `rejournal` phase is not
  checked in hostd (not in the decision); mgmt checks it.
- `cmd/tw/kv.go`: `tw kv key ls` ends with
  `  n unreadable entries left out (…)` when the count is non-zero;
  `--json` has `unreadable` (`kvResult.Unreadable`, omitted when 0);
  `schema/cli.schema.json` gained the optional property.
  `cmd/tw/devconsole.go`: the dev console's namespace page shows the
  count as a note.
- `internal/kvwire/fuzz_kvwire_test.go`: `FuzzDecode`'s #998 oracles
  fail outright (no `TW_FUZZ_STRICT` gate): `CheckEntry` agrees with
  `CheckKey`/`CheckMetadata` on the decoded header, and `Fold` yields no
  item and `unreadable == 1` for such an entry, the item (or nothing for
  a delete or an expired key) otherwise. The saved input
  `testdata/fuzz/FuzzDecode/433b7daade7da9f5` and the three bad seeds
  stay as the regression corpus. The "delete carrying value bytes"
  oracle is dropped: nothing refuses one (`Encode` writes it when asked)
  and `Fold` ignores the bytes; the harness says so. `FuzzFoldPage`'s
  reference replay skips and counts records whose key fails `CheckKey`
  (`fuzzAlphabet` spells "", "." and ".."), and the count is checked.
  `scripts/fuzz.sh` had no SKIP line for kvwire; none was needed.
- Tests: `internal/kvwire/check_test.go` (`TestCheckEntry`,
  `TestFoldSkipsUnreadable`: one bad entry among good ones keeps the
  good keys with count 1; every kind of bad entry; a bad put before a
  good one; a non-entry still fails), `mgmt/kv_unreadable_test.go`
  (`TestKVListCountsUnreadable`: the journal API refuses five kinds of
  bad entry from host and admin with the index, nothing appended; three
  bad entries written straight to the store list as `unreadable: 3`
  with the good keys on every page, get/put/delete keep working),
  `hostd/storekvcheck_internal_test.go`
  (`TestStoreAppendRefusesUnreadableKV`: 400 names the entry index,
  mgmt sees nothing; a kvwire batch and r2 bytes reach mgmt unchanged),
  `cmd/tw/kv_unreadable_test.go` (`TestCLIKVListUnreadable`, against a
  stub mgmt: the line for 2 and 1, nothing for 0, `--json` with and
  without the field, schema-checked). `mgmt/stores_test.go`'s `entry`
  helper gives a no-ckey entry the KV key `-` (`entryHeader`), since the
  gate now refuses an empty key.
- `docs/kv.md`: a paragraph on the line; `changes/fix-kvwire-fold-998.md`
  (`kind: fix`, `upgrade: [cli-json, protocol]`, which `make
  changes-check` requires for `schema/cli.schema.json` and
  `api/openapi.yaml`).
- `security/LEDGER.md`: no row covers #998 or kvwire; none added (rows
  are edited in place only).


## Tests run (tails verbatim)

All from the worktree with `PATH=$HOME/sdk/go1.27.5/bin:$PATH`, after
`make deps` (workerd for the hostd tests). `origin/master` (through
#1059) was merged before the PR; the merge was clean and `make api`
after it produced no diff. The results below are from the merged tree
unless marked (pre-merge).

- `make lint`:
  ```
  check-secrets-test: ok (11 fixtures)
  check-secrets: ok
  exit: 0
  ```
  (`api-check` needs the generated files committed: on the uncommitted
  tree it reports them as stale.)
- `go test -count=1 ./internal/kvwire/ ./mgmt/ ./cmd/tw/`:
  ```
  ok  	github.com/rosskukulinski/tailworks/internal/kvwire	0.118s
  ok  	github.com/rosskukulinski/tailworks/mgmt	73.344s
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	192.374s
  exit: 0
  ```
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' ./internal/kvwire/`:
  ```
  ok  	github.com/rosskukulinski/tailworks/internal/kvwire	0.056s
  ```
  (Before the fix the same command failed on the #998 seeds.)
- Campaigns (pre-merge), `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz '^<F>$' -fuzztime=20s -parallel 4 ./internal/kvwire/`,
  no new input under `testdata/fuzz`:
  ```
  == FuzzDecode
  fuzz: elapsed: 20s, execs: 3710246 (179645/sec), new interesting: 397 (total: 413)
  PASS
  == FuzzFoldPage
  fuzz: elapsed: 21s, execs: 471120 (0/sec), new interesting: 43 (total: 48)
  PASS
  == FuzzEncodeDecode
  fuzz: elapsed: 21s, execs: 595546 (0/sec), new interesting: 128 (total: 136)
  PASS
  ```
- `go test -count=1 ./hostd/ -run 'KV|Kv|Store|Append'` (with workerd):
  ```
  ok  	github.com/rosskukulinski/tailworks/hostd	78.133s
  exit: 0
  ```
  With `-v` (pre-merge): PASS TestStoreAppendRefusesUnreadableKV,
  TestWorkersKV, TestWorkersKVMove, TestWorkersKVRetiredJournal,
  TestPlatformStore, TestPlatformStoreJournalRewound,
  TestStoreNoopWriteChecksJournal, TestStoreReadDeadline,
  TestRealMgmtStores; SKIP TestKVTTLAfterClockStepBack ("the clock
  preload library is Linux only", unrelated).
- `go test -count=1 ./schema/` (pre-merge): `ok  	github.com/rosskukulinski/tailworks/schema	0.140s`.
- `make changes-check` (in `make lint`): passes with
  `upgrade: [cli-json, protocol]`.
- `TW_TEST_PG_NAME=tw-test-pg-998 make test-pg` (no mgmt store code
  changed; run because `mgmt/stores_test.go`'s `entry` helper changed and
  the store tests run on Postgres). First run (pre-merge, with lint and
  the hostd tests running at the same time): the store phase passed
  (`ok  	github.com/rosskukulinski/tailworks/mgmt	214.322s`, with
  `TestStoreKVJournalRefusesNonKVWire` and `TestCheckStoreEntries` on
  Postgres); the API phase failed on `TestAPIRateLimitBehindTailnetHandler`
  with `dial tcp 127.0.0.1:32893: connect: can't assign requested
  address` (the machine ran out of ephemeral ports; nothing of this
  branch). Rerun alone on the merged tree:
  ```
  ok  	github.com/rosskukulinski/tailworks/mgmt	106.867s
  ok  	github.com/rosskukulinski/tailworks/mgmt	147.747s
  exit: 0
  ```
  `TestKVListCountsUnreadable` is not in the script's `-run` filters, so
  it runs on SQLite only (as `TestKVAdmin` does).

## Left out

- Full `make test` (the packages this branch touches ran in full; the
  rest is unchanged by it).
- hostd checks the `append` op only, as decided; a `rejournal` append
  phase goes to mgmt, which checks it (`RejournalStoreHost`).
- No cleanup for an unreadable entry already in a journal: it stays
  counted until the namespace is deleted; nothing new can add one.
