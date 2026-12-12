---
kind: fix
upgrade: [cli-json]
---
`tw status` no longer lists an undeployed workload as failed
(`✗ … stopped · lease revoked`) until the host agent restarts. Workloads the
host stopped because they are no longer assigned to it (undeployed, or moved
to another host) are left out of the text output and of `workloads` in
`tw status --json`. A workload that is stopped but still assigned, such as
one fenced after the host lost contact with mgmt, is still listed.
