---
kind: fix
upgrade: []
---
A mint whose commit timed out against a slow store no longer loses its
credential (issue #1053). When the commit of a new object's auth key
returned an error, mgmt re-read the object to tell a commit that had
landed from one that had not. If that read failed too, it treated the
outcome as "did not land" and deleted the key and the custody entry of
an object the commit had in fact minted: the object stayed `minted`,
every credential release answered `custody: not found`, and it never
became ready. The outcome is now three-valued. The read is retried
within the mint's budget, and an outcome still unknown is settled later
on a fresh context: the attempt is kept when the object holds its key
and undone otherwise, bounded to about two minutes before mgmt gives up
and logs the IDs at error (the key expires at the API within 5 minutes).
The unknown case is logged at warn (`mint outcome unknown; reconciling`)
and counted in `tw.platform.mint.unknown` by how it settled (`kept`,
`undone`, `unresolved`). The pooled-key adoption path had the same flaw
and gets the same fix.
