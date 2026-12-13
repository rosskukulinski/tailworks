---
kind: fix
upgrade: []
---
A bug in one tenant's goroutine no longer takes the whole host down. A Go
panic anywhere in tw-hostd used to end the process, and with it every
tenant's nodes and workloads on that host (and mgmt, in single mode),
until the service manager restarted it (issue #896). hostd now recovers
panics at the goroutine roots that serve one tenant and hold no shared
state: a tenant's ingress requests, an instance's host API and egress
proxies, egress TCP tunnels, container exec streams, an instance's
process supervisors, a workload's telemetry exports, cron and queue runs
and path probes. Only that goroutine ends; the request, if one was being
served, gets `500 internal`. Each recovered panic is one `ERROR` line in
the host's log with the tenant, workload, role and stack, and one count
in the new `tw.host.panics` metric (`tw_host_panics_total`, by
`tw.tenant.id`, `tw.workload`, `tw.role`). A panic in a goroutine that
owns shared host state (the heartbeat and assignment loops, object and
workload state changes, the tenant registries) still exits the process on
purpose: a half-updated state would be worse than the restart.
