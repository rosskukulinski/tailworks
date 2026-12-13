# Audit run: December 2026

The first run of the program in [`../AUDIT.md`](../AUDIT.md), on master at
the commit this directory was added. Tracking issue: [#855](https://github.com/rosskukulinski/tailworks/issues/855).
Work items: GitHub label `audit-2026-12`.

| Effort | Report | What it inventories |
|---|---|---|
| Security: control plane | [security-mgmt.md](security-mgmt.md) | every `/v1` operation and MCP tool: caller class, tenant scope, lease fence, validation, audit; custody and crypto; the store layer; the admin UI; claims |
| Security: data plane and supply chain | [security-dataplane.md](security-dataplane.md) | every ingress path's identity pipeline; the egress (SSRF) classifier; public ingress; the platform wrapper against hostile tenant code; release, install and upstream pins; rendering and logs; claims |
| Architecture | [architecture.md](architecture.md) | dependency map; invariant catalogue; failure modes; RFC and ADR drift; complexity and seams; data and state; scalability; operability; assessment |
| Processes | [processes.md](processes.md) | every process and its privilege; every IPC channel; the sandbox profiles against the documented table; the root helper; the host ↔ guest protocol; lifecycle |
| Fuzzing | [fuzzing.md](fuzzing.md) | every parser of less-trusted input, scored; the program design; the first wave of harnesses and their results |
| ADR review | [adrs.md](adrs.md) | every ADR with a verdict on whether the decision was right, what it has cost, and which to revisit; the ADR process itself |

Findings that met the disclosure gate in `AUDIT.md` (Critical, High on
boundary B1, cross-tenant, or root-helper escalation) are not in these
files. Each report says how many it withheld.
