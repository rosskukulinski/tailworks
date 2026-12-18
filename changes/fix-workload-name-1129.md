---
kind: fix
upgrade: [protocol]
---
A workload name that the host can't run is now refused up front (issue
#1129). `tw deploy`, `tw dev`, `tw policy`, and the commands that take the
workload from the app in the current directory (`tw d1`, `kv`, `r2`,
`secret`, `store`) check the name before building or uploading anything.
The error says where the name came from (for example wrangler.jsonc
`"name"`), states the rule (lowercase letters, digits and `-`, starting
with a letter or digit, at most 41 characters), and shows how to fix it:
rename it, or pass `--name` / `--workload`. Before, an app named
`MyWorker` got a bare "not a DNS label" error.

The mgmt API now uses the host's rule too. The workload patterns in
`api/openapi.yaml` (`DeploymentCreate.workload`, the `workload` path
parameter, a queue call's `workload` query parameter, public names and the
workload part of a volume ID) go from 63 characters to 41. The deploy
handler checks the same rule as well, and so does the check on preview
and replica names. A name of 42 to 63 characters already failed on the
host, so nothing that deploys today stops working. It now gets
`400 bad_request` from mgmt instead of a failed deployment.

Operator action: none.
