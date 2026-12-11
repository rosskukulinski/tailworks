---
kind: feature
upgrade: [cli-json, config-default]
---
`tw up --join <file>` adds a machine as a host: run `tw host add <host-id>` where mgmt runs, install tw on the new machine, copy the join file there and run `tw up --join <host-id>.join.env`. That machine runs only the host agent (no mgmt, no OAuth client) under the same supervisor and login service as any `tw up`, and `tw status`, `tw doctor`, `tw logs --component hostd`, `tw down` and `tw upgrade` work there. `tw.json` records it as mode `joined`, so a plain `tw up` brings the same host back. `tw host add` now prints `tw up --join` as the step on the new machine; `tw-hostd -join-token-file` stays the low-level path for containers and hand-written units. `tw up --json` and `tw status --json` on a joined host carry `joinedTo` (mgmt's URL).
