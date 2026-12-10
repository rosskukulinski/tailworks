---
kind: fix
upgrade: [cli-json]
---
`tw status` on a linked machine no longer reports a list mgmt didn't
answer as empty. When the tenants, hosts or a tenant's deployments list
fails (for example a 503 `store_unavailable`), that line reads "unknown"
with the error, status is unhealthy and exits non-zero, and `--json` has
the error in `tenantsError`, `hostsError` or the tenant's
`deploymentsError` with `healthy: false`. Before, a failed request printed
"healthy · 0 deployments". mgmt's `GET /v1/deployments` likewise returns
the store error instead of leaving out a deployment it couldn't read.
