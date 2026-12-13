# ADR-<slug>: <the decision in one sentence; the index row repeats it>

**Date:** YYYY-MM-DD
**Status:** Proposed (branch `<branch>`, issue #NNN).

<!-- How to use this file: copy it to docs/design/adr/<slug>.md, keep the
four section headings below, fill them in, and delete the comments.
AGENTS.md rule 5 has the naming rules (a slug while Proposed, a number at
merge); README.md in this directory has the status vocabulary and the index.
`docs:TestADRIndex` checks the result and names what is missing. -->

## Context

What is true today that forces a decision: the measurements, the issue,
the review finding, the upstream constraint. Cite files and line numbers,
issues and ledger IDs rather than describing them. Say what is *not* in
scope.

## Decision

What was decided, numbered so a later ADR or a code comment can cite one
item (`ADR-NNN decision 3`). Write the decision as built where it already
is; where it isn't, say so here, not only in a status line a reader may
skip. When a later change reverses part of it, don't rewrite it: add a
dated `**Amendment (YYYY-MM-DD, …):**` paragraph here that says what
changed and which ADR or issue changed it, and update the status.

## Alternatives considered

Each option that was weighed, one paragraph each, with why it lost.
Include doing nothing. An ADR that needs more than about 400 lines for
this is an options document: keep the decision here and move the analysis
to `docs/design/notes/<slug>.md`, linked from this section (ADR-060 is the
first case; `TestADRIndex` enforces the limit for ADRs dated 2026-12-12 or
later).

## Consequences and residual risks

What the decision costs and what it leaves open: the limits an operator
sees, the security residual (link `security/THREAT-MODEL.md` or the
ledger), what later work has to re-derive, and the measurement that would
change the verdict. Add a *Lesson* line when the decision taught one
(ADR-025 has one).

<!-- The status line at the top says where the decision stands. It starts
with one of these words, in the file and in the README.md row:

  Proposed      on a branch; names the branch and the issue. The file is
                <slug>.md and the title `# ADR-<slug>`. Re-date the draft
                when you revise it: a draft older than 14 days fails CI.
  Accepted      decided. Say *built*, *partly built* (what is and what
                isn't) or *not built*, and where the results are: a
                status file, a test suite, a user doc.
  Amended       accepted, then changed in part by a dated amendment
                paragraph under the decision. The original text stays.
  Superseded [in part] by ADR-NNN
                a later ADR replaces the decision, or the named parts.
  Deferred      accepted, not built, no date to build it; say what would
                revive it.
  Withdrawn     no longer the design; say what replaced it.
  Rejected      considered and refused; kept for the record. -->
