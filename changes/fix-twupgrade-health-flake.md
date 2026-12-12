---
kind: fix
upgrade: []
---
`tw upgrade` on a `tw up` machine now flushes the installed release and the
backup to disk (and drops the extracted release) before it starts the new
release. On a slow disk the new tw-mgmt's first store writes used to wait
behind that writeback, so mgmt didn't answer during the health check and the
upgrade was rolled back with only a timeout as the reason. A failed health
check now also reports what mgmt last said (for example that it runs the
wrong version) when a later check got no answer.
