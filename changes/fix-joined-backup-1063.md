---
kind: fix
upgrade: [cli-json]
---
`tw backup` and `tw restore` work on a host joined with `tw up --join`
(issue #1063). There is no control plane on such a host, but `tw backup`
used to describe one: its `backup.json` said `"store": "sqlite"` with every
migration pending, an empty `mgmt/mgmt.db` was created in the backup, and
the output told you it held the custody key. `tw restore` of that backup
then copied the empty store into the state dir and failed at the restore
fence (`restore_failed`: no such table `leases`). Now the backup holds the
host's Durable Object storage, fs R2 bytes and `tw.json`, with `"store":
"none"` and `"custody": "none"` in `backup.json` (new values in the `tw
backup --json` and `tw restore --json` output), and `tw restore` of it on
that host puts `hostd/` back, keeps what it replaced in
`backups/<time>-before-restore`, leaves `tw.json` and the node state alone
and runs no fence. A backup an older tw took on a joined host (the one
that says `"sqlite"`) restores the same way there: `tw restore` goes by its
`tw.json`. `tw restore` refuses a control-plane backup on a joined host,
and a joined host's backup, old or new, on the mgmt machine
(`bad_request`), where it used to replace the store with the empty one;
`tw backup --hostd=false` is refused on a joined host. `mgmt.CheckSchema`
(`tw-mgmt migrate --check`) reports a missing SQLite store instead of
creating an empty one.
