# ADR-063: netd is a Go library inside tw-hostd, one registry per tenant, not a process per tenant

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what has been built since the
first host agent: one `netd.Registry` per tenant in the tw-hostd process
(`hostd/tenant.go`, `netd.New`), in-process same-host hops
(`netd/samehost.go`), and `cmd/tw-netd` only as the `make e2e-local`
harness. Results: [footprint.md](../../footprint.md),
[hosts.md](../../hosts.md#one-process-by-default-scale-out-with-tw-host-add),
the RFC As built row "§4.1, §4.2". Backfilled from the 2026-12 ADR and
architecture reviews (issues #918, #908); the shared-fate consequence is
[#896](https://github.com/rosskukulinski/tailworks/issues/896) (open,
`needs-decision`), which this ADR records and does not decide.

## Context

- The RFC (§4.1, §4.2) and ADR-005 designed `netd[tenant]` as one process
  per (tenant, host), supervised by tw-hostd, so that a crash or a memory
  blow-up stayed with one tenant.
- Every tenant node is a tsnet node with its own WireGuard engine, netmap
  and MagicDNS view. netd has to see every node's flows for the egress
  guard (ADR-019), tier 1 kill (RST in-flight flows), per-object
  attribution and the same-host hop between workloads.
- A host runs as one unprivileged user, apart from the microVM helper
  (ADR-024). A process per tenant would need a supervisor, a control
  socket and credential per process, and a way for hostd to drive ingress,
  kills and certificates across that boundary.

## Decision

1. **netd is a Go package** (`netd`), and **tw-hostd holds one
   `netd.Registry` per tenant** in its own process (`hostd/tenant.go`). The
   registry owns that tenant's nodes (tsnet servers), WhoIs, the egress
   guard, the public-ingress listeners (ADR-029) and the tailnet HTTPS
   listeners (ADR-061).
2. **Tenants are separated inside the process by the registry**: node state
   directories (`<state>/tenants/<id>/nodes`), the key source, the caller
   certificate source and the egress gate are per registry, and hostd's
   ingress handler is bound to the tenant.
3. **Same-host calls between workloads take netd's in-process hop**
   (`netd/samehost.go`) under the same policy check as a tailnet hop
   (ADR-019 rule 2, ADR-053).
4. **With `tw up`'s default `"mode": "single"`, mgmt runs in the same
   process as the host agent** (`cmd/tw/up.go` wires the embedded host
   through `inproc.NewClient`); `tw up --separate-host` makes them two
   children of the supervisor ([hosts.md](../../hosts.md)).
5. **`cmd/tw-netd` is a test harness** for `make e2e-local` and is not
   shipped.

## Alternatives considered

- **A process per (tenant, host), as designed.** Confines a crash and a
  memory blow-up to one tenant and gives each tenant's keys their own
  address space. Costs a supervisor, a per-tenant control socket and
  credential, a second hop for ingress and kills, and one tsnet stack's
  base memory per tenant regardless of load. Not built; whether to do it,
  or to recover per registry instead, is #896.
- **One tsnet node per host for every tenant** (the option ADR-005
  rejected). Loses per-workload and per-object tailnet identity, which is
  the product.
- **A netd daemon per host (one process, all tenants) with hostd as its
  client.** The same failure domain as the library, with an extra socket
  and hop and nothing gained.

## Consequences and residual risks

- Fewer processes, one tsnet stack per tenant inside one Go heap, no
  per-tenant supervisor, and in-process same-host hops. This is what lets
  `tw up` be one process and add one device to the tailnet.
- **Shared fate.** One process holds every tenant's node keys on the host
  (`security/THREAT-MODEL.md`: a host is trusted for the leases it holds,
  B4). No `recover()` guards a tenant's goroutines: a panic in one tenant's
  node ends the process, every tenant's nodes on the host with it, and in
  single mode the control plane too, until the service manager restarts it
  (`tw up --service`; a `tw up` without it is not restarted). Restart
  rejoins nodes from saved state at roughly 11 nodes/s per process (RFC
  §9) and restarts every workload's workerd. Recorded in #896; not yet in
  `security-model.md` "Availability between tenants".
- **Memory per tenant is uncapped** inside the process; the host advertises
  a node capacity derived from RAM instead
  ([limits.md](../../limits.md#hosts-and-the-microvm-tier)).
- **Confidentiality between tenants does not depend on the layout.** It
  rests on each node's netmap (what a node can see), on the per-workload
  sandbox (ADR-023, ADR-067) and on hostd checking every request against
  the instance it arrived from; the red team's cross-tenant attempts failed
  on those, not on a process boundary.
- Residual: a cross-tenant availability event (one tenant's panic) that the
  design did not intend and the docs do not yet list; the fix options
  (recover at goroutine roots, `--separate-host` by default for
  multi-tenant installs, or document and test the restart) are #896's.
