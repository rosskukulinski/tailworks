---
kind: fix
upgrade: []
---
`tw upgrade` on a host joined with `tw up --join` no longer treats it as a
control plane (issue #1098). Its `--plan` listed a backup of the state
dir's `mgmt/` (store + custody), a store restore and the release's
contract migrations; its backup held an empty `mgmt/`; and when the new
release failed its health check, the automatic rollback restored and
fenced the empty `mgmt/mgmt.db` an older `tw restore` could leave on such
a host (#1063), failed with `no such table: leases` and left tailworks
stopped. Now the plan, the backup and the rollback there are `tw.json`'s
alone: no store is read, copied, restored or fenced, and the hints after a
failed upgrade or rollback name `tw logs --component hostd` instead of
mgmt's log. `tw upgrade rollback` with another joined host's backup is
refused (`bad_request`) before anything changes, since that backup's
`tw.json` would make this machine the other host; `--restore` skips such a
backup. The supervisor no longer creates an empty `mgmt/` in a joined
host's state dir.
