---
kind: feature
upgrade: [protocol]
---
`tw undeploy <workload> --forget` now also removes the tailnet policy
entries `tw policy --apply` / `tw deploy --apply-policy` wrote for the
workload, when no other workload's latest deployment on the tailnet needs
them (issue #850): its `tagOwners` keys, its `tailnet.connects` grants,
the caller grant, its Service's `autoApprovers.services` entry, and the
funnel `nodeAttrs` once no public workload is left. Only entries a
`policy_apply` audit record shows tailworks wrote are candidates, so the
operator's own entries are never touched; an entry the operator edited
since, a key the operator added an owner to, and a tag the rest of the
policy still uses all stay. The write is checked to remove exactly those
entries and change nothing else, validated, and written with If-Match;
it's audited `policy_remove`. This is the one policy write that isn't
additive (RT-06; security/LEDGER.md C12).

Only an admin's forget writes the policy (as only an admin may run
`tw policy --apply`); a tenant deployer's forget lists the entries in
`policyNotRemoved` instead. So does a forget whose credential lacks
Policy File write, or that hits a conflict: the forget itself still
succeeds. `--keep-policy` (`keepPolicy=true`) leaves the policy alone.

Operator action: none. With audit retention on (`-audit-max-age`,
`-audit-max-records`), entries whose `policy_apply` record was pruned are
no longer known to be tailworks' and stay.
