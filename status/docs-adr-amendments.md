Last update: 2026-12-12 22:35 PT. Issues #905, #913 and #915 (audit 2026-12, decisions of 2026-12-13): fleet backup documented as per machine, the default-tier ADR drafted, ADR-044/038 restated as the bucketless mode, ADR-060 Q.15 decided and the `tw deploy` D1 replay warning built. Follow-up filed: #1063.

## What changed

### #913: the default tier (option a)

- `docs/design/adr/default-tier.md` (new, draft `ADR-default-tier` per
  AGENTS.md rule 5; the lead numbers it at merge): the process tier is the
  default on every host; it is a sandbox against bugs in trusted code, not
  a boundary against hostile code; an operator who does not trust the code
  uses the microVM tier, `"tier": "microvm"` per workload or `tw tenant set
  <tenant> --tier microvm` per tenant. Alternatives (b) microVM where
  available, (c) `"trusted": false`, a second workerd per class, doing
  nothing. Status says what is built and what is not (the deploy warning
  for agent templates or public routes on a shared process-tier host, the
  posture as a placement input).
- `tw up --help` has no tier flag (`-default-tier` was removed in #530), so
  the docs name the two settings that exist, exactly as `tw tenant set
  --help` and `docs/tailworks-jsonc.md` spell them.
- ADR-007: status and a dated amendment pointing at the decision; ADR-067:
  status and the two "#913 open" lines; index rows for 007 and 067.
- `docs/security-model.md` "Isolation tiers": the trust statement (what
  the process tier protects against, what it doesn't, what to do);
  `security/THREAT-MODEL.md` §3: the same statement and a Revised line;
  `docs/INSTALL.md` "Isolation": the two settings; RFC As built row
  §1/§4.8 links the ADR.

### #915: ADR-044/038 as the bucketless mode, Q.15 decided (option b)

- ADR-044 and ADR-038: the title (the decision line the index row repeats)
  says "the bucketless mode (with a DO bucket, ADR-060 applies)"; status
  Amended (2026-12-13); a dated amendment under Decision(s). ADR-038's
  amendment records Q.15 as (b): warn at deploy and document, with why (a)
  and (c) lost. ADR-060: the Context bullet, the Consequences bullet and
  §9 record Q.15 as decided. Index rows for 038 and 044.
- The warning is in this PR (contained): `internal/d1mig/nondeterministic.go`
  (`NonDeterministic`, `ScanNonDeterministic`: CURRENT_TIMESTAMP/TIME/DATE,
  `random()`, `randomblob()`, the date functions on `'now'` or with no
  argument; comments, quoted identifiers, literals and `t.random` columns
  skipped) and `cmd/tw/deploy_d1replay.go` (`noteD1Replay`: scans the
  app's migrations per `d1_databases` entry, and only when something is
  found asks `GET /v1/hosts/{id}` for the placed host's `features`; warns
  once per database when the host has no `do-bucket:` feature, as a `!`
  line and in `--json` `warnings`; says nothing when the lookup fails). One
  call added in `cmd/tw/app.go` after placement.
- `docs/d1.md`: the intro names the two modes; the consequences bullet says
  a rebuild re-evaluates such SQL, that `tw deploy` warns, and that a
  bucket install is restored, not replayed.
- #38: closed with a pointer to ADR-060 (comment on the issue).

### #905: `tw backup` covers this machine (option b)

- `docs/INSTALL.md`: the "Other hosts" bullet points at a new "Several
  hosts" section: what the mgmt machine's and each joined host's `tw
  backup` hold, that a fleet backup waits for a second multi-host operator
  (one sentence), the by-hand restore of a joined host's backup (`tw
  restore` fails on it, see #1063), the bucket case, microVM volumes and
  Node data dirs.
- `tw backup --help`: "this machine", "other hosts take their own tw
  backup" (`cmd/tw/main.go`; `make cli-docs` regenerated `docs/cli.md`).
- ADR-012: a dated amendment recording the decision (the issue's "done
  when" asks for an ADR amendment, 012 or 056); index row.
- Finding, confirmed by running a built `tw` against a joined state dir:
  `tw backup` there writes `"store": "sqlite"` and an empty `mgmt/mgmt.db`
  (created by `mgmt.CheckSchema` opening a missing file) and prints the
  custody-key line; `tw restore` of that backup restores `hostd/` and then
  fails at the restore fence (`no such table: leases`), leaving a stray
  `mgmt/mgmt.db`. Filed as #1063 (`audit-2026-12`, `agent-ready`) with the
  fix spelled out.

### Release notes

- `changes/docs-adr-amendments.md` (`kind: fix`, `upgrade: []`).

## Tests

`sh scripts/docs-only.sh` → `docs-only: no; not prose:` (the Go files), so
the full gates apply.

```
$ go test -count=1 ./docs/ ./cmd/tw/ ./internal/d1mig/
ok  	github.com/rosskukulinski/tailworks/docs	0.429s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	34.160s
ok  	github.com/rosskukulinski/tailworks/internal/d1mig	0.140s
```

```
$ make cli-docs
TW_UPDATE_CLI_DOCS=1 go test ./cmd/tw -run '^TestCLIReferenceUpToDate$' -count=1
ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.774s
```

```
$ make lint
...
check-secrets-test: ok (11 fixtures)
check-secrets: ok
make lint exit: 0
```

Not run: `make test-pg`, `make e2e-placement` (no store or placement code
changed; the deploy warning reads the app's migration files and one host
record over the existing API).
