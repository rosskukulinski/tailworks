Last update: 2026-12-12 PT. Branch was `stoic-deer` while the work ran (the issue footers say so); renamed before the PR. All six workstreams reported; 73 issues filed (#878–#920, #921–#953) under `audit-2026-12`, tracking #855; 23 ledger rows added; 13 fuzz harness files and 12 seeds added.

# stoic-deer: audit program (security, architecture, processes, fuzzing)

Prompted by the question whether tailworks' architecture and security
footprint hold up to scrutiny. The standing red team (`security/LOOP.md`,
37 fixed ledger rows, 0 open at the start of this work) is hypothesis
driven; nothing before this was coverage based. This branch adds the
program (`security/AUDIT.md`), the December 2026 run
(`security/audit-2026-12/`), the first wave of fuzz harnesses, and the
`audit-2026-12` issues.

## Reconnaissance (before spawning)

- Existing security artifacts: `security/{THREAT-MODEL,RED-TEAM,LEDGER,LOOP}.md`,
  `security/attacks/` (10 regression tests). Labels `security`,
  `security-review` exist; 0 open `security` issues; 20 open issues total.
- Existing fuzz targets: 4 (`hostd/vm/helper.FuzzRegionTable`,
  `internal/replicaname.FuzzGroup`, `internal/policy.FuzzMergeAdditive`,
  `internal/cron.FuzzParse`); no `make fuzz`, no fuzz CI job.
- CI security tooling: gofmt, vet, staticcheck, govulncheck, check-secrets.
  No CodeQL/gosec/semgrep.
- Processes: `tw`, `tw-mgmt`, `tw-hostd` (+netd library), workerd/node
  children under `internal/procsb` / Seatbelt, `tw-vmhelper` (root),
  Firecracker + jailer, `tw-guestd` over vsock, `tw-vz`, containers.
- Unix-socket and `exec.Command` sites enumerated (see `security/audit-2026-12/processes.md`).

## Status

Tracking issue: #855 (label `audit-2026-12`).

### Workstreams

| Workstream | Report | Result |
|---|---|---|
| Security: control plane | `security/audit-2026-12/security-mgmt.md` | 124 operationIds + MCP + /v2 in the matrix; I1 holds on every host write; no cross-tenant IDOR. 7 public findings (1 Medium, rest Low/Info); **1 Critical withheld** (private advisory). Issues #878–#882. |
| Security: data plane and supply chain | `security/audit-2026-12/security-dataplane.md` | I3 and I9 hold on all 8 ingress paths; SSRF classifier refused every probe; release chain verifies before it runs; 18 of 20 claims accurate. 8 Low findings. Issues #883–#890. |
| Processes | `security/audit-2026-12/processes.md` | process/privilege map, IPC inventory with I8 verdicts, sandbox table cell-by-cell. 5 public findings (1 Medium); **1 High on B1 withheld** (private advisory, `needs-decision`). Issues #891–#895. |
| Architecture | `security/audit-2026-12/architecture.md` | dependency map, invariant catalogue, FMEA, drift, seams. 17 findings (3 high impact: no panic isolation in hostd, heartbeat fan-in N+1, replica/consistency design has no ADR). Issues #896–#912. |
| ADR review | `security/audit-2026-12/adrs.md` | 57 ADRs: 31 sound, 18 sound-but-costly, 3 questionable (038/044 journaled stores, 049 egress default), 5 premature, 0 wrong; 9 shipped decisions have no ADR. Issues #913–#915, #917–#920. |
| Fuzzing | `security/audit-2026-12/fuzzing.md` | inventory of 60+ parsers scored; 13 new harness files, 27 targets, 60–180 s each: no panics, 12 oracle findings (1 Medium: SSRF guard lacks Azure 168.63.129.16; rest Low/Info), 12 crash inputs committed as seeds (default mode logs, `TW_FUZZ_STRICT=1` fails). Issues #921–#953. |

### Verification before filing

An independent second reader (fresh agent, given the code and the reports, not the auditors' conclusions) re-traced all 20 public security findings: 16 CONFIRMED, 2 CONFIRMED as PLAUSIBLE, 2 DOWNGRADED (SM-02: documented design, ADR-036; SM-03: already LEDGER H14), 0 REFUTED. One evidence trace (SD-01's socket path) was wrong and is corrected in the report. Four architecture claims were spot-checked by the lead against the code (recover() sites, N+1 `GetLease` in `Assignments`, reaper interval and indexes, 21 optional store interfaces / 68 `Store` methods): all exact. The two withheld findings were re-traced by the lead link by link.

### Disclosure

Two findings met the gate in `security/AUDIT.md` (1 Critical, 1 High on B1). They were kept out of the repo and the issues until their fixes merged the same day: #959 (`H-release-artifact-path`) and #958 (`H-vmhelper-tenant-reach`). The maintainer decided against an advisory or a patch release because tailworks is pre-launch; the reports now describe both.

## Commands run and results (merged with origin/master at fa305a57)

- `make lint`: first run failed on staticcheck ST1018 (raw U+202E characters in
  string literals of `internal/termsafe/fuzz_termsafe_test.go` and
  `hostd/bundle/fuzz_assetrules_test.go`); escaped as `\u202e`, rerun green
  (see the PR for the final run).
- `make test`: green, 73 packages `ok`, 0 `FAIL` (Go with `-race`, plus the JS
  package tests).
- Seed-only runs of every new harness: `go test -run '^Fuzz' ./netd/sbxnet/
  ./netd/publicip/ ./hostd/bundle/ ./hostd/gen/ ./internal/termsafe/
  ./internal/publicspec/ ./internal/caps/ ./internal/srcmap/ ./internal/pages/
  ./internal/releasesig/`, `go test -run '^Fuzz(ChainHashAgreement|CanonicalizeRaw)$'
  ./mgmt/`, `go test -run '^(FuzzStripIdentityHeaders|TestIdentityHeadersSetByTailworksAreStripped)$'
  ./netd/`: all `ok`.
- `TW_FUZZ_STRICT=1 go test -run '^FuzzString$' ./internal/termsafe/`: `FAIL`,
  as intended: the committed seeds reproduce FZ-11 and FZ-12.
- `go test ./docs/`: `ok`.
- Fuzz campaigns (darwin/arm64, `-parallel 4`, 60 s per target, 180 s for the
  top three; execs per target in `security/audit-2026-12/fuzzing.md` §3): no
  panics; 12 oracle findings, all filed.
- Skipped: every live or Docker suite (nothing here touches a running system).
  The two withheld findings' live impact needs a Linux root host with KVM and
  is marked PLAUSIBLE where not executable.

## Not done, by design

- No production code was changed (AUDIT.md: an audit never fixes what it
  finds; the fixes are the `agent-ready` issues).
- The two withheld findings were fixed and merged the same day (#958, #959);
  their LEDGER rows are **fixed**.
- `make fuzz` and the nightly fuzz job are #933; ClusterFuzzLite is #934.
