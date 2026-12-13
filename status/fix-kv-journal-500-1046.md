# fix-kv-journal-500-1046

Last update: 2026-12-12 21:30 PT. kv store journal appends refuse non-kvwire entries (issue #1046); based on #1042 (`fuzz-v1-openapi`).

## What changed

- `mgmt/stores_kvcheck.go` (new): `checkStoreEntries(kind, entries)`. For
  a `kv` store it decodes every entry with `kvwire.Decode` and refuses the
  batch with `400 bad_request`, message `entries[<i>]: kvwire: …` for the
  first bad entry. Other kinds (`r2`, `d1`, anything else) are not checked.
  No new error code; the read path (`kvFold`) is unchanged.
- `mgmt/stores.go`: one call in `Mgmt.AppendStore`, after the size limits
  and before the store is looked up or created, so a refused first append
  creates no store and a refused batch appends nothing.
- `mgmt/storerejournal.go`: the same one call in the `append` phase of
  `RejournalStoreHost`. That host endpoint wrote entries to a kv store's
  rebuilt journal with the same gap (not named in the issue; same fix).
- Tests: `mgmt/stores_kvcheck_test.go` (raw entry → 400 `entries[0]`;
  kvwire entry → 201 and reads back through the KV value API; bad entry at
  index 2 → 400 `entries[2]`, from host and admin, nothing appended;
  rejournal-host append checked; r2 still takes raw bytes; unit test of
  `checkStoreEntries`). The store test helper `entry()` in
  `mgmt/stores_test.go` now writes kvwire entries (most store tests use a
  `kv` store for opaque data), with `sizedEntry`/`entryLen`/`entryValue`
  for the tests that count bytes or read data back (quota, limits,
  degraded, recover, rejournal tests).
- `mgmt/fuzz_v1spec_test.go`: `fuzzFixedMisses` lists (operation, kind)
  misses whose fix has landed; one of them is fatal without
  `TW_FUZZ_STRICT`. It holds `GetKVValue server-error` (#1046). The two
  seeds (`AppendStoreJournal-before-GetKVValue-server-error`,
  `GetKVValue-server-error`) stay as its regression corpus. Other classes'
  gating is unchanged (#1045).
- `scripts/fuzz.sh`: the `FuzzV1Spec` SKIP line no longer mentions the
  kvwire 500; the skip stays while #1045 is open.
- `changes/fix-kv-journal-500-1046.md` (kind `fix`, `upgrade: []`).

## Tests run

- `go test -count=1 ./mgmt/ -run 'KV|Kv|Store|Journal'`:
  `ok  	github.com/rosskukulinski/tailworks/mgmt	2.316s`
- `go test -count=1 ./mgmt/`: `ok  	github.com/rosskukulinski/tailworks/mgmt	19.930s`
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzV1Spec$' ./mgmt/ 2>&1 | grep -c "GetKVValue.*server-error"`:
  `0` (no `server-error` miss of any operation). The strict run still fails
  on the #1045 `accepted` misses (GetWorkloadPublic, ListAudit,
  ListObjects, ListKVKeys, …), as expected.
- `go test -count=1 -run '^FuzzV1Spec$' ./mgmt/`: `ok  	github.com/rosskukulinski/tailworks/mgmt	1.135s`
- Regression check of the gate: with the check disabled, the non-strict
  seed run fails with `GetKVValue … server-error: 500 internal … (a regression of #1046)`.
- `make test-pg`: both runs `ok` (`83.104s`, `75.262s`), exit 0; the new
  tests ran on Postgres (`--- PASS: TestStoreKVJournalRefusesNonKVWire`).
- `go test -count=1 ./hostd/ -run 'KV|Kv'` with workerd (`npm ci`):
  `TestWorkersKV`, `TestWorkersKVMove`, `TestWorkersKVRetiredJournal` pass
  (kv.js-encoded writes through real mgmt still append).
- `go test -count=1 ./cmd/tw/ -run 'KV|Kv|Store'`: ok.
- `make lint`: exit 0. `make changes-check`: `check-changes: ok (no upgrade-relevant paths changed)`.

## Left out

- Full `make test` (shared machine; ran the mgmt package, the hostd KV
  tests and the cmd/tw store/KV tests instead).
- The read path still answers 500 for a journal that already holds a
  non-kvwire entry (written before this fix); the issue keeps the read
  path as it is. No cleanup for such a journal is added here.
