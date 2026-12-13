---
kind: security
upgrade: [protocol]
---
`tw-hostd` now refuses an upgrade order for a release older than the one it
runs unless the order is marked as a downgrade (`409 downgrade_refused`), so
a wrong or compromised tw-mgmt can't roll a host back to a release with a
known bug (issue #886, audit finding security-dataplane SD-04). Versions
compare as `MAJOR.MINOR.PATCH`, a commit or `-dirty` suffix ignored; a host
whose version isn't a release version (a `dev` build) never refuses. mgmt
sets the mark only for a run started with the new `tw upgrade fleet
<version> --downgrade`, which also plans a step for hosts that run a newer
release than the target (a run without it skips them, as before, and the
plan now says that `--downgrade` would install it). A host's refusal pauses
the run at once with the host's reason, visible in `tw upgrade fleet
status`, and is audited as a `deny` with code `downgrade_refused`. On the
API, `UpgradeRequest`, `UpgradePlan` and `UpgradeRun` gain an optional
boolean `downgrade`, and the push order (`POST /v1/push/upgrade`) carries
`downgrade: true` for such a run.

Operator action: none for an upgrade. To roll hosts back to an older
release, roll tw-mgmt back first (`tw upgrade rollback` on its machine, or
your deployment system), then `tw upgrade fleet <version> --downgrade`;
`tw upgrade fleet <version>` alone skips the newer hosts, as it did before.
A tw-mgmt from before this release never sets the mark, so a new host under
an old mgmt takes upgrades as before and refuses only downgrades.
