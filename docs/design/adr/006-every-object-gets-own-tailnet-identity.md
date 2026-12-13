# ADR-006: Every object gets its own tailnet identity

**Date:** 2026-11-07
**Status:** Accepted (Ross). Amended 2026-11-21 with the alternatives and the measurements (below).
**Context (added 2026-12-12):** ADR-001 made identity granularity (per
host, per script, per object) the central design question, and ADR-005 left
open how granular a workload is. Agents are the flagship use case: a
sub-agent, or a tool call, that the tailnet itself can see, grant to, log
and kill has to be a node of its own.
**Decision:** Each DO-like object instance, not just each deployment, is a distinct node in its owner's tailnet, with its own MagicDNS name, its own tags and grants, and its own entries in flow logs.
**Consequences:**
- Node count scales with the object count, so churn, netmap size, ephemeral cleanup and per-node host memory become first-order design problems.
- Hibernation must keep the identity reachable: the host-side node stays up while compute sleeps.
- The ADR-005 open question on workload granularity is resolved: "per object".

## Amendment 2026-11-21: alternatives, and the measurements (issue #114)

The decision was recorded without the alternatives. These were on the
table, and still are for any one class:

- **One node per workload, with attribution in the application.** The
  workload's node is the only tailnet identity; tailworks names the object
  in a header, a log field or an on-behalf-of assertion (ADR-010). This is
  what `"node": false` and plain-DO egress (`"egress": "workload"`) ship
  today, and it costs one node per workload instead of one per object.
  It lost as the default because the tailnet can't see the object: grants
  can't tell two objects of a workload apart, flow logs and WhoIs show the
  workload, and a kill is all or nothing for the workload. The attribution
  is something tailworks says, which a peer has to trust, rather than
  something the coordination server enforces.
- **Tailscale Services.** One `svc:` name in front of the workload's
  nodes, so callers address a stable name and the hosts behind it can
  change. Services give a workload a name and HTTPS (tailworks uses them so:
  [services.md](../../services.md)), but a Service is a destination, not
  a source: outbound traffic still leaves as whatever node sent it, and a
  Service per object would cost a Service per object, with nothing gained
  over a node. Services are also not available on Headscale (ADR-015).
- **Per-class opt-in.** A class gets its own nodes only when it asks for
  them. This is what was built: a class gets nodes when it lists tags in
  `tailnet.objects`, and `"node": false` makes it internal
  ([concepts.md](../../concepts.md)). It refines the decision rather than
  replacing it: the per-object identity is there for the classes whose
  objects act on their own (agents, sub-agents, anything that calls other
  tailnet services), and classes that are only state pay nothing.

  *Amendment (#492):* an unlisted class is internal (`"node": false`: a
  plain DO, as on Cloudflare), whether or not the app has a
  `tailworks.jsonc`. Listing it with tags opts it into a node per object
  and facet mode. Before, any `tailworks.jsonc` turned every unlisted
  class into a facet with no node, so adding a three-line file changed DO
  semantics and storage.

Per-object won for the classes that opt in because it is the only option
where the tailnet itself (grants, WhoIs, flow logs, kill by device) sees
each object, with no tailworks code in the trust path.

**What it costs, measured** ([limits.md](../../limits.md#per-node-memory-measured)):
about 2.5 MB of host RAM per idle node and 4 MB under request load at
N = 100–500 on Linux and macOS, when objects see only their callers. When
every object sees every other, the per-node cost grows with N (4.7–12 MB at
N = 100), and 500 such nodes in one process did not finish on Linux. One
host registers 50 fresh nodes with production control in 2.6–6.3 s, at the
rate netd's join concurrency allows
([limits.md](../../limits.md#registration-rate-measured)). The host's
advertised node capacity is derived from these figures (`hostd/capacitynodes.go`).

## Amendment 2026-12-09: a workload's node is named after the workload (issue #714)

**Decision (Ross):** workloads get stable names, as on Cloudflare, where a
Worker's identity is its `name` and deploys are versions behind it. A
workload's entry node (its default export, namespace `_workload`) is named
`t.Name(workload)`: the workload name with the tenant's name prefix
(ADR-043), behind the host's `--hostname-prefix` (`tw-` from `tw up`), so
a sibling can call `http://tw-<workload>/`. Per-object nodes keep their
ID-derived names, as above. Before, the entry node was named from its
object ID too (`tw-<workload>-<id>`), which nothing outside tailworks
could predict.

- **Same node, same name.** The entry node's object ID is deterministic,
  so a redeploy keeps the node and its name. After `tw undeploy` (or
  `tw down --purge`) the next deploy deletes the old device before the new
  node registers, so Tailscale never hands out `tw-<workload>-1`.
- **Public workloads keep the ID-derived name.** A workload that declares
  `"public"` has a public node named `t.Name(workload)`: that name is its
  public URL (ADR-029 D2) and is claimed per tailnet (H10), so the public
  node keeps it and the entry node stays `tw-<workload>-<id>`. When a
  redeploy removes `"public"`, the public node's device is deleted before
  the entry node takes the name; when one adds it, the entry node goes back
  to its ID-derived name before the public node is created.
- **Reserved names.** A workload whose name would be one of tailworks' own
  nodes', bare or behind `tw-` (`tw-mgmt`, `tw-host…`: `publicReservedName`),
  keeps the ID-derived name instead of being refused, so existing
  deployments still deploy. Other tenants can't collide: two tenants on one
  tailnet have distinct name prefixes (ADR-043 D5).
- **Existing nodes are renamed in place** at their next deploy, by the
  node itself (LocalAPI, as for pool nodes, ADR-031), and reported to mgmt
  with the new MagicDNS name. If control gives another name than asked
  (another device holds it), the node keeps its old name. mgmt gives the
  stable name only to an entry node on a host that advertises the
  `workload-node-name` feature, so an older host keeps the old names until
  it is upgraded.
- **Replicas and previews** are workloads of their own (`<workload>--r2`,
  the preview alias), so each gets its own name.

Code: `mgmt/workloadname.go`, `hostd/entryname.go`.
