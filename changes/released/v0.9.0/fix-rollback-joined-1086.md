---
kind: fix
upgrade: [cli-json]
---
`tw upgrade rollback --restore` (or with a backup dir) works on a host
joined with `tw up --join` (issue #1086). It used to take the host's
`tw upgrade` backup for a Postgres install's: it created an empty `mgmt/`
in the state dir, printed `pg_restore` and `tw-mgmt restore-fence` steps
that don't apply to a host with no control plane, and left tailworks
stopped. Now it puts back what the host's backup holds, `tw.json` and,
from a `tw backup` taken there, the host's Durable Object storage and R2
bytes, runs no restore fence, starts the host again and reports
`"store": "none"` (a new value in the `tw upgrade rollback --json`
output). It keeps the `tw.json` it replaces in
`backups/<time>-before-rollback` first, and creates no `mgmt/` there.
Without `--restore` only the binaries go back, as before. A joined host's
backup is refused on a machine that isn't a joined host, and a control
plane's backup on a joined host (`bad_request`), before anything changes;
so is a backup whose `backup.json` this tw can't read, on any machine
(it used to be found out after tailworks had stopped).
