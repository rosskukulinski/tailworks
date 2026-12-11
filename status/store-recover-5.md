Last update: 2026-12-11 00:10 PT. ADR-060 step 5 (part 1): recover from a retired journal, 7-day retention, I.14 messages.

# ADR-060 step 5, part 1

## What's built

- **Retention (REC.16a):** `mgmt/storerecover.go` `purgeRetiredJournals`,
  called from the reaper tick: stores retired more than
  `RetiredJournalKeep` (7 days) ago lose their journal entries
  (`stores.journal_purged_at`, expand-only migration
  `202612110600_store_journal_purged`), audited `store_journal_purge`.
  `Store.retired.journalPurgedAt` shows it.
- **Recover (I.13a):** `POST …/stores/{kind}/{name}/recover` (admin,
  tenant:data), `tw store recover <d1|kv> <name> --from-journal [--yes]`
  (new `tw store` command, `cmd/tw/store.go`). The store's object on the
  holder reads its retired journal (`GET …/journal?retired=true`, hosts
  only; hostd `read` with `retired`), wipes the kind's tables and replays
  it in one transaction, stays replicated. KV and D1 only (an R2 reset
  deletes live blobs). Refusals: journaled store and R2 → 400, purged →
  409 `store_journal_gone`. Audited `store_recover`.
- **Messages (I.14):** the no-host reason for a missing DO bucket and
  `--force-takeover`'s help say handed-over stores refuse service on a
  host without the bucket.
- Spec (recover op, `retired` read param, `journalPurgedAt`,
  `store_journal_gone`, audit kinds), `docs/errors.md`,
  `docs/do-replication.md`, `docs/cli.md`.

## Tests

- `go test ./mgmt -run 'TestPurgeRetiredJournals|TestRecoverStoreRefusals|TestStoreRetire|TestStores'`:
  pass (purge on both dialects via `forEachStore`).
- `go test ./cmd/tw -run TestCLIStoreRecover`: pass.
- `TestStoresReplicated` (e2e-do-cluster): recover of D1 and KV after the
  moves brings them back to the hand-over (0 rows, `{k00: v00}`), R2
  untouched, writes work after. Pass.
- `make lint`: pass. `make test`: first run failed `TestPublicIngress`
  (hostd public ingress, `connection refused` on its local port; unrelated),
  which passed `-race -count=3` alone; a first run also failed
  `TestCLIJSONContract` until `tw store` was in `cliSurface` and
  `schema/cli.schema.json` (fixed). Everything else passed.
- `make test-pg`: pass. `make e2e-upgrade`: pass.
