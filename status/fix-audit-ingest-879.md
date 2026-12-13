Last update: 2026-12-13 PT. Issue #879 implemented (lenient but annotated); verification results below.

# fix-audit-ingest-879: audit ingest annotates stale `servedBy`, clamps host `ts`

Issue [#879](https://github.com/rosskukulinski/tailworks/issues/879)
(December 2026 audit, workstream security-mgmt, finding SM-04; LEDGER
`H-audit-servedby`). Maintainer decision (2026-12-13): keep a record whose
`servedBy` is not the current assignment but annotate it; clamp a
host-supplied `ts` to a window around mgmt's store clock; strict rejection
is revisited with the retention design.

## What was built

- **`mgmt/audit_ingest_checks.go`** (new): `auditIngestChecks`, run once per
  `IngestAudit` batch (store clock read once, one deployment lookup per
  workload). For each stored record it returns the `ts` to index it under
  and mgmt's note, `AuditIngest`:
  - `servedByStale: true` + `assignedTo`: the host was not assigned the
    object's workload when the record arrived and had not been for
    `AuditTSPast`: the workload's newest deployment is another host's and
    older than that (a move), or the host's own and stopped longer ago than
    that (an undeploy). `assignedTo` is the host holding it now, absent when
    undeployed. Within `AuditTSPast` of the move the old host's trailing
    records carry no note (they are in flight when a workload moves).
  - `tsOriginal` + `tsClamp` (`past` | `future` | `invalid`): the record's
    own `ts` was more than `AuditTSPast` behind the store clock, more than
    `AuditTSFuture` ahead, or not an RFC 3339 time; the record is indexed at
    the window's edge (the store clock when invalid) and the host's value is
    kept in the note (`raw.ts` has it too, as signed).
  - Window: `AuditTSPast = 60 s` (relation `≥ NamespaceLeaseTTL +
    FenceMargin`: a host that kept its lease through a blip delivers records
    that old legitimately, plus the host-to-mgmt clock allowance),
    `AuditTSFuture = 5 s` (`≥ FenceMargin`). Asserted in
    `TestTimingRelations`; row added to ADR-028 "Timing relations".
- **Storage:** `ingest TEXT NOT NULL DEFAULT ''` column on `audit`
  (migration `202612132100_audit_ingest.sql`, expand-only, both dialects, the
  house style of every other `audit` column), written with the row, JSON of
  `AuditIngest` or `''`. It is mgmt's, like `seq` and `chain`:
  outside the hashed body, so `VerifyChain` is unchanged and chains verify
  with or without it; `raw` keeps the record exactly as the host signed it.
  `IngestAudit` (`mgmt/service.go`) gained one call and two fields;
  `appendAuditTx`/`listAudit` (`mgmt/sqlstore.go`) the column.
- **Surface:** `AuditRecord.ingest` (readOnly) and schema `AuditIngest` in
  `api/openapi.yaml` (`make api` regenerated the Go types and
  `docs/contracts/mgmt-api.md`); `tw audit --json` carries `ingest`
  (`schema/cli.schema.json`), the text view and the console append `⚠ …`
  via `internal/auditfmt.IngestNote` (shared wording). `docs/security-model.md`
  "Host records mgmt annotates" documents it for readers.
- **Not changed:** what ingest refuses (`bad_host_sig`, `audit_object_foreign`,
  chain linking) and the hash-chain rules. hostd is untouched. Records with
  an unknown object (purged after an undeploy) get no `servedBy` note, as
  before they got no `servedBy` check.
- `security/LEDGER.md` row `H-audit-servedby` → **fixed** (in place).
  `changes/fix-audit-ingest-879.md`: `kind: security`,
  `upgrade: [schema-expand, protocol, cli-json]` (the lead's brief guessed
  `[]`; `scripts/check-changes.sh` requires all three for the migration, the
  spec change and the CLI schema change).

## Tests added

- `mgmt.TestAPIAuditIngestStaleServedBy`: h1 serves the workload (no note);
  a `replace`+`forceTakeover` move to h2, h1's trailing record within the
  grace (no note); store clock +61 s: h1's record is noted
  `{servedByStale, assignedTo: h2}`, h2's is not; undeploy, +61 s: h1's
  record noted `{servedByStale}`; both chains keep every record and
  verify. Decisions on the store clock (`SetClock`), no sleeps.
- `mgmt.TestAPIAuditIngestClampsTS`: in-window, both window edges
  (untouched), an hour past (`past`), an hour ahead (`future`), `"yesterday"`
  (`invalid`); indexed `ts`, note and untouched `raw.ts` checked; `since=`
  finds the clamped record at its indexed time.
- `mgmt.TestAuditTSOriginal` (the 64-char cap, rune-safe);
  `mgmt.TestTimingRelations` (the two relations).
- Test names match `scripts/test-pg.sh`'s `-run` groups (`Audit`, `API`), so
  `make test-pg` runs them against Postgres too.

## Verification
