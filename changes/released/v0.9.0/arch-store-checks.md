---
kind: feature
upgrade: []
---
mgmt's store is checked before it is served (issues #906, #907).

- **SQLite integrity check on open.** tw-mgmt runs SQLite's
  `PRAGMA integrity_check` (`quick_check` on a database over 64 MiB) every
  time it opens `mgmt.db`, and refuses to start on a damaged file with
  `store_corrupt`, which names what SQLite found and how to restore a
  backup, instead of serving a database that fails at the first read or
  write to reach the bad page. `tw restore` refuses a backup that fails
  it the same way.
- **`tw doctor` `store_integrity`.** The same check on a read-only
  connection, so it runs next to a serving mgmt; on Postgres, which has
  no such check, a connection and clock probe.
- tw-mgmt logs at start which store it runs on and, as a warning, any
  optional store capability it lacks (each one is a feature that would
  otherwise be silently off).

Operator action: none. The check reads the whole database once per
start; a store that fails it was already damaged, so restore a backup
([docs/errors.md](docs/errors.md#store_corrupt)).
