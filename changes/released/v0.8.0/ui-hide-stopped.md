---
kind: fix
upgrade: []
---
The mgmt console (`/ui/`) now lists what `tw ls` lists: the overview, tenant
and objects pages hide stopped (undeployed) deployments and objects that are
no longer live, and say how many they hid. "Show stopped and killed" (`?all=1`)
lists them all. On the objects page an explicit status filter still wins, so
`status=killed` lists the killed objects. A deployment's or object's own page
is unchanged.
