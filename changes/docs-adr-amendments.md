---
kind: fix
upgrade: []
---
`tw deploy` warns when a D1 migration uses SQL that SQLite evaluates at run
time (`DEFAULT CURRENT_TIMESTAMP`, `random()`, `datetime('now')`, …) and the
database stays in mgmt's journal because the workload's host has no DO
bucket: a host that rebuilds such a database from the journal evaluates
that SQL again, so a timestamp or a random key differs from the one whose
write was acknowledged (ADR-038 as amended, ADR-060 Q.15, issue #915). The
warning names the database, the migration and the construct; `docs/d1.md`
says what to do (bind the value from JS). With a DO bucket nothing is
said: the database is in replicated DO storage and is restored, not
replayed.

`tw backup --help` says the backup covers this machine; other hosts take
their own (`docs/INSTALL.md` "Several hosts", issue #905).
