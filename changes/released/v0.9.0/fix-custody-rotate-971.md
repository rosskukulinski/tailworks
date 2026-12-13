---
kind: feature
upgrade: [protocol, cli-json]
---
`tw custody rotate` re-seals every file custody entry (Worker secrets,
store and queue data keys, volume keys, object and warm keys, the OBO root
keys, the shared ID secret) under a new custody key and retires the old
one (issue #971). A copy of the state directory then stops decrypting what
is sealed from that point on; the values themselves don't change, so
secrets the copy could have read still have to be changed by hand
(`docs/secrets.md` "Rotating the custody key" says when to run it and
what else to do). It runs with tailworks stopped, like `tw custody
migrate`, maps every entry to its name the same way (an entry no name maps
to is refused before anything is written), reads every entry back under
the new key before the old one goes, and finishes an interrupted run when
run again. The rotation is a `custody_rotate` record on the mgmt audit
chain (a new `AuditKind` value; counts only), and `tw custody rotate
--json` is in `schema/cli.schema.json`. On setec custody there is nothing
here to rotate: the command says so and exits 0.

`tw doctor` has a new `custody_key` check: the file custody key's age (the
time since `custody.key` was written: the install, or the last rotation),
warning past 365 days; it fails on a key tw-mgmt would refuse and on a
rotation left unfinished, which tw-mgmt now also refuses to start on.

Operator action: none for the upgrade. If you treated tw-mgmt's state
directory as exposed after the release-artifact fix (#959), the remedy
that release note said did not exist yet is now `tw down`,
`tw custody rotate`, `tw up`, then delete the backups from before (they
hold the old key).
