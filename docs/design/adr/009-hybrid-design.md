# ADR-009: Hybrid design: B's control/security model, A's upstream alignment

**Date:** 2026-11-07
**Status:** Amended 2026-12-12 (see below): two of A's specifics were
reversed; B's control model stands. Originally: Accepted (lead, after Phase 3
review; see review/resolutions.md).
**Context:** Security review rated B stronger: platform-set egress, node-bound assertions, key release tied to the lease, and hosts with no minting credential. OSS and DX reviews rated A stronger: stock DO code, upstream workerd alignment, less lock-in.
**Decision:** The controller owns each object's node lifecycle and key custody, as in B. DO execution is stock workerd namespaces (no facets). Distribution follows upstream workerd cluster mode through public hooks, as in A.
**Amendment (2026-12-12, ADR review, issue #919):** Two of A's specifics
were reversed by later decisions; B's control and security model stands.
(1) "No facets": Dynamic Worker facets are the mechanism for every class
that opts into a node per object (ADR-006, amendment of 2026-11-21; ADR-019
rule 5), because they are what gives each object its own egress identity; a
class without a node runs as a stock DO namespace and keeps its alarms. So
the "Rejected: B's facets" line below no longer holds as written: the choice
is per class, and facets' cost (no alarms) is the standing trade. (2)
"Through public hooks": workerd's cluster mode was adopted as shipped
(ADR-056 option A, 2026-11-30), not through upstream hooks, which never
landed and cannot be asked for under the project's no-upstream-PRs rule;
ADR-012's v1 gate on those hooks was dropped the same way.
**Rejected:** B's facets, which lose alarms and cross-host RPC. B's per-region Raft (ADR-011). A's Biscuit tokens (ADR-010). A's reading of workerd's private bucket layout.
**Consequences (added 2026-12-12, from the 2026-12 ADR review):** B's half
is why the red team's cross-tenant attempts failed (`security/RED-TEAM.md`):
the controller owns node lifecycle and key custody, egress is platform-set,
and key release is tied to the lease (ADR-034). A's half cost the amendment
above: upstream alignment is kept where workerd's shipped surface allows
(stock DO code, bindings, cluster mode) and given up where only an
experimental feature (facets) gives the product its per-object identity.
