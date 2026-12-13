# ADR-005: One tailnet node per workload; multi-tailnet hosts; management plane + tenant data planes

**Date:** 2026-11-07
**Status:** Accepted (Ross).
**Context:** Workloads may belong to different tailnets, even on one host and even when self-hosted.
**Decision:** Each workload joins its owner's tailnet as its own node. A host runs nodes in N tailnets. A management plane (its own node in the operator tailnet) supervises the workloads, holds placement and leases, and never shares a node identity with them. The same design must work Tailscale-hosted and self-hosted.
**Consequences:** This supersedes the "one node per host" option (A in the earlier plan). Tenant isolation becomes a first-class requirement, at the process level or stronger. Credential bootstrap is per-tenant. Control-plane load is per workload node in each tenant tailnet, so it's modest per tailnet. Open: how granular a "workload" is (deployment vs DO instance).
**As built (2026-12-12, issues #908, #896):** Built as decided: each workload
is a node in its owner's tailnet, a host serves N tailnets, and mgmt is its
own node (`tag:tw-mgmt`) that never shares an identity with a workload. What
differs is the process layout. netd, which the RFC (§4.1, §4.2) designed as
one process per (tenant, host), is a Go library inside `tw-hostd`: one
`netd.Registry` per tenant in the host agent's process (`hostd/tenant.go`;
[ADR-063](063-netd-in-hostd.md)). With `tw up`'s default single mode, mgmt
runs in that process too. The consequence is shared fate: a panic in any
goroutine serving one tenant's node ends the process, and with it every
tenant's nodes on the host (in single mode, the control plane as well), until
the service manager restarts it ([#896](https://github.com/rosskukulinski/tailworks/issues/896), open, `needs-decision`).
Tenant *confidentiality* is unaffected by the layout: it rests on each node's
netmap and on the per-workload sandbox, not on a process boundary
(`security/THREAT-MODEL.md` §2, §5). The open question above ("how granular a
workload is") was answered by ADR-006 (a node per object, opt-in per class)
and [ADR-067](067-isolation-unit.md) (the workload is the unit of
isolation).
