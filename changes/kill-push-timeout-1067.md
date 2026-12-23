---
kind: fix
upgrade: []
---
A kill on a loaded host is no longer reported as not pushed when it did
land (#1067). hostd answers mgmt's kill push only after workerd confirms
the in-process kill, which can take several seconds on a busy host, but
mgmt gave up on every push after 2 s. The kill push now has its own
timeout, 5 s by default, and other pushes keep 2 s. mgmt also logs a
`kill spans` line for each kill (load, store, push and post-push times),
like `mint spans`, so a slow kill shows where the time went.

Operator action: none.
