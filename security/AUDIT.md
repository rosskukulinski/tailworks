# Audit program: security, architecture, processes, fuzzing

`security/LOOP.md` is a standing red team: it picks one hypothesis, tries
to break one headline claim, and records the result in `LEDGER.md`. It is
good at depth and bad at coverage: nothing in it ever asks "has every route
been looked at", "has every socket been looked at", or "has every parser
been fuzzed". This document is the other half: five coverage-based audits,
each with an artifact whose rows can be counted, so "we looked" can be
checked rather than believed. Four cover the system as built; the fifth
reviews the decisions that built it.

The December 2026 run is in [`audit-2026-12/`](audit-2026-12/README.md).
Work items carry the GitHub label `audit-2026-12`; the tracking issue is
linked from that README.

## The five efforts

Each effort answers one question, owns one scope, produces artifacts with
countable rows, and is done when the acceptance criteria hold. Findings
from every effort go through the same issue format and the same
disclosure gate (below).

### 1. Security audit (control plane, data plane, supply chain)

**Question.** For every request tailworks accepts and every artifact it
trusts, who may send it, what checks it, and is the check tested?

**Scope.** `mgmt/` and `api/openapi.yaml` (every operationId and every
MCP tool); `netd/` and `hostd/gen` (every ingress path and the egress
guard); `internal/releasesig`, `internal/release`, the install scripts,
the release and publish workflows, and every pinned upstream
(`docs/RELEASING.md`, "Upstream advisories").

**Method.** Matrices, not hypotheses:

- *Route authorization matrix*: operationId × caller class × tenant-scope
  check (`file:line`) × lease or epoch fence for host writes (invariant
  I1) × request validation × audit kind. Diffed against the table in
  `RED-TEAM.md` Pass 3.
- *Ingress identity pipeline*: per ingress path, the strip list applied
  vs the complete set of identity headers tailworks writes (invariants I3
  and I9), the WhoIs call, seal verification, kill-marker checks.
- *Egress classifier table*: every address family and translation form
  the SSRF guard must refuse, with the enforcing line and a probe input.
- *Supply-chain checklist*: signing, pinning, verification order,
  extraction, provenance, for each artifact a host or a developer machine
  downloads.
- *Claims audit*: each security claim in `docs/security-model.md` and the
  docs it links → enforcing `file:line`, pinning test, verdict (accurate,
  overstated, stale). Overstated claims become findings.

**Acceptance.** Every operationId has a row and every cell names a line
or says `none`; every identity header tailworks writes is in a strip list
pinned by a test; every claim in `docs/security-model.md` has an enforcing
line and a pinning test, or has been rewritten.

### 2. Architecture audit

**Question.** Does the system as built hold the invariants its design
relies on, what happens when each component fails, and where has the
code left the written design behind?

**Scope.** `docs/design/RFC.md` and every ADR; `mgmt`, `hostd`, `netd`
and `internal/mgmtd`, `internal/hostdrun`, `internal/features`,
`internal/version/protocols`; the e2e suites, read as the evidence for
each failure mode.

**Method.**

- *Component and dependency map* from `go list -deps` per binary:
  coupling hotspots, the reach into `tailscale.com` and gVisor internals,
  the consequences of netd-as-a-library.
- *Invariant catalogue*: each safety and liveness invariant (lease and
  epoch fencing, one writer per stateful namespace, the database as the
  lease clock and self-fencing, kill semantics, audit-chain continuity,
  journal ordering, secret release at epoch, version-skew window) with
  its enforcing line and its test.
- *Failure-mode table* (FMEA): one row per failure (mgmt down, store
  partitioned, host partitioned, clock skew, disk full, crash loops,
  reboot mid-deploy, skewed replicas, bucket outage, …) with detection,
  behaviour, impact, the suite that proves it, and the gap.
- *Drift list*: ADR status vs code; decisions in code with no ADR;
  stale "As built" rows.
- *Complexity and seams*: hotspot files, god objects, duplicated
  store paths, with refactors that respect `AGENTS.md`'s parallel-branch
  rules.
- *Data and state*, *scalability*, *operability*: where state lives and
  who owns its lifecycle; what breaks first at 10×; what an operator can
  see when something is wrong.

**Acceptance.** Every invariant names an enforcing line and a test or
has an issue; every FMEA row names a suite or has an issue; the ADR
index's status column matches the code; design calls the audit cannot
make are filed `needs-decision` with options and a recommendation.

### 3. Multi-process security audit

**Question.** For every process tailworks runs and every channel between
two of them, who can connect, what is validated, and what does a
compromise of one side buy on the other?

**Scope.** `tw`, `tw-mgmt`, `tw-hostd` (with netd), workerd and Node
children, the sandbox launcher (`internal/procsb`, `hostd/seatbelt*.go`),
`tw-vmhelper` (root), Firecracker and its jailer, `tw-guestd` and the
vsock protocol (`guest/proto`), `tw-vz`, the container runtime, the
supervisor (`tw up`, launchd, systemd), and the state and run directories.

**Method.**

- *Process and privilege map*: binary, uid, how started, lifetime,
  secrets in memory, sandbox, what kills it.
- *IPC inventory*: endpoint, transport, permissions, who can connect,
  authn, authz, per-field validation, limits, failure unit (session or
  process), `file:line`; a verdict on invariant I8 per channel.
- *Sandbox profile review*: the Landlock, seccomp and Seatbelt rules
  against the table in `docs/security-model.md`, cell by cell, plus
  fail-open paths and fd and environment hygiene.
- *Root-helper review* and *host ↔ guest protocol review*: every message
  field, both trust directions.
- *Lifecycle review*: start and stop ordering, orphans, crash recovery,
  zeroization, upgrade restarts.

**Acceptance.** Every channel has a row with authn, authz and
validation named; every cell of the sandbox table is accurate or has been
rewritten; every privileged helper fails a session, never the process,
on any single bad message (I8), pinned by a test under
`security/attacks/`.

### 4. Fuzzing

**Question.** Which parsers take bytes from a less-trusted party, and
which of them has been fuzzed against an oracle stronger than "doesn't
panic"?

**Scope.** Every decoder or interpreter of input from the internet,
tenant code, a tenant admin, a host, the guest or VMM, the tailnet admin's
policy, or a release server. The runtime itself (workerd, V8) is upstream's
and out of scope here.

**Method.**

- *Untrusted-input inventory*: package and function, source and trust
  level, format, the process that would crash and the consequence, existing
  tests and fuzz, and a priority score (trust distance × blast radius ×
  parser complexity ÷ existing coverage).
- *Harness conventions*: Go native fuzzing (`testing.F`) in
  `<pkg>/fuzz_<topic>_test.go`; seeds under `testdata/fuzz/<FuzzName>`;
  every crash becomes a committed regression seed; oracles are round-trip,
  canonical form, differential (two implementations must agree) and
  invariant (a parsed `lim` is a subset of its parent; a verified chain
  never accepts a mutated record; escaped output has no control bytes).
- *Infrastructure*: `make fuzz` (every `Fuzz*` for `FUZZ_TIME`, sharded;
  `scripts/fuzz.sh`), `make fuzz-cover` (what a target's corpus reaches;
  `scripts/fuzz-cover.sh`), the `fuzz` job in nightly.yml that uploads
  crashers and opens or updates one issue, as `v8-check` does
  (`scripts/fuzz-issue.sh`; docs/testing.md "Fuzzing tailworks itself");
  a decision on ClusterFuzzLite (#934).

**Acceptance.** Every inventory row above the priority cut-off has a
harness with committed seeds; the nightly job runs them; every crash it
finds has a regression seed and an issue within a day.

### 5. ADR review

**Question.** Was each recorded decision the right call, what has it cost
since, and which should be revisited? (The architecture audit asks
whether the code matches the ADR; this asks whether the ADR was right.)

**Scope.** Every ADR in `docs/design/adr/`, the RFC's "As built",
"Alternatives considered" and "Open questions" sections, and the evidence
of consequences: findings in `RED-TEAM.md` and `LEDGER.md` that stem from a
decision, issues, `status/` files recording pain, later ADRs that had to
amend an earlier one, measured limits.

**Method.** One row per ADR with a verdict on a fixed scale (`sound`;
`sound, costly`; `questionable`; `wrong`; `premature`; `too late`) and an
evidence pointer; deep dives on the most consequential decisions, each
naming the alternatives the ADR considered and the ones it did not, what
happened since, and what a superseding ADR would say; cross-cutting
patterns (decisions made in a batch, compatibility-driven vs
model-driven decisions, security defaults that favour adoption, costs the
"Consequences" section under-stated); and a review of the ADR process
itself (are alternatives, consequences, dates and status recorded; are
Accepted ADRs re-examined when a later one amends them).

**Acceptance.** Every ADR has a row; every `wrong` or `questionable`
verdict has a `needs-decision` issue proposing a superseding or amending
`ADR-<slug>` with options and a recommendation; process fixes (a
consequences template, a re-examination rule on amendment) are filed
`agent-ready`.

## How work items flow

- **Label.** Every issue from an audit run carries that run's label
  (`audit-2026-12`) and exactly one of `agent-ready` or `needs-decision`
  (`AGENTS.md`, "Issue labels"). Security findings also carry `security`.
- **Issue body.** Workstream; severity (the `RED-TEAM.md` Pass 1 scale)
  or impact; verdict (CONFIRMED or PLAUSIBLE, `LOOP.md` hard rule 6);
  the trust boundary (`THREAT-MODEL.md` §2); evidence as `file:line` with
  a one-sentence trace per line; whether it was already known and where;
  what to change; done-when; which suites from `AGENTS.md`'s table to run;
  for `needs-decision`, the options, a recommendation and what happens
  meanwhile.
- **Ledger.** A CONFIRMED or PLAUSIBLE security finding also gets a row
  in `LEDGER.md` (`H-<slug>`, status `open`, linking the issue), so the
  standing loop picks it up and the fix is pinned by a test under
  `security/attacks/`.
- **Disclosure gate.** A Critical, a High on boundary B1 (tenant code ↔
  platform), anything cross-tenant, or any privilege escalation to the
  root helper is not written into this repository or a public issue until
  it is fixed. It goes to a private advisory (`SECURITY.md`); the public
  report says how many items were withheld and at what severity
  (`LOOP.md` hard rule 8).
- **Verification before filing.** A finding becomes an issue only after
  a second reader, given the code and not the first reader's conclusion,
  agrees with the `file:line` trace and the severity (the Verifier role
  in `LOOP.md`). PLAUSIBLE items say what would execute them.
- **No duplicates.** Before filing, search `LEDGER.md`, `RED-TEAM.md`,
  the docs' "Known gaps", and open and closed `security` and
  `security-review` issues. "Already known: partially" is a valid answer;
  the issue then says what is new.

## Running it with agents

An audit run is one lead and one agent per effort (the security audit
splits in two: control plane; data plane and supply chain), six agents in
all. The lead does the reconnaissance once (layout, existing ledger,
labels, open issues, IPC sites, exec sites, existing fuzz targets) and
spawns the six as forks of that context, so each starts with the same map
and no two redo it.

- **Model and effort.** The audits trace real code paths across
  tens of thousands of lines and must tell a live check from dead code;
  run them on the most capable model available, at maximum reasoning
  effort, in parallel. Mechanical steps (filing issues, formatting
  tables, running seed-only tests) do not need that and run on a cheaper
  model or inline.
- **Writes.** Audits are read-only on the tree except their own report
  under `security/audit-<YYYY-MM>/` (one file per effort, no shared
  file) and, for fuzzing, new `fuzz_*_test.go` files only. Production
  code is never changed during an audit, even to fix a crash: the crash
  is written up and filed.
- **Budget.** Fuzzers run at `-parallel 4`, at most three at once, 60 s
  per target (180 s for the top three) in the first wave; the nightly job
  owns the long runs. Nothing live: no tailnets, no VMs, no root (the
  `LOOP.md` hermetic rule). Linux-only and root-only paths are reviewed
  from code and marked PLAUSIBLE, naming what would execute them.
- **Report shape.** Each report is the artifact tables first, then
  numbered findings, then issue drafts in the format above, then proposed
  ledger rows. The lead verifies, dedupes, files, and writes
  `status/<branch>.md` with the commands run.

## When to run it again

- A new route, MCP tool, process, IPC channel or parser lands: the
  matching matrix gets its row in the same PR (a reviewer can ask for it
  by pointing at the artifact).
- Before a public launch (`pre-launch`, #327) and after any change to a
  trust boundary (a new tier, a new helper, a new ingress path): the
  affected effort runs in full.
- Otherwise once a quarter, as a fresh-eyes pass over what
  `git log --since` touched, the way `LOOP.md` step 1d does.
