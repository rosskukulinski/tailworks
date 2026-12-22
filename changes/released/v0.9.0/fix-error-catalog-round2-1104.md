---
kind: security
upgrade: []
---
A decision on an approval no longer answers with whatever code the
workload's runtime gave back when it didn't take the decision (issue
#1104). On the workload's node (`POST /_tw/approvals/<workflow>/<instance>`)
and through mgmt (`tw approve`, the admin UI), the host now passes on only
the runtime's `bad_request`, `unknown_object` and `upstream_unavailable`,
with its message. Any other answer, including codes only the host's own
checks answer (`cap_missing`, `no_identity`, `approval_not_pending`), is
`503 upstream_unavailable` naming the runtime's status and code but not its
text, and the host's log keeps what the runtime said. The approval stays
pending, as before.

`docs/errors.md` has entries for `container_error` and
`intercept_unavailable`, the codes `ctx.container` throws or answers itself,
and its entries are in alphabetical order again. Its source column now
names hostd for `bootstrap_failed`, `identity_pending`, `killed`,
`unknown_store` and `unknown_workload`, and mgmt for `already_stopped`. The
test `make test-docs` runs also fails when an entry is out of order, or
doesn't name a component that answers its code.

ADR-029 is amended: the deploy preflight's name check is name ownership
(`409 public_name_owned`); whether MagicDNS renamed the public node is
checked by the host after the node joins (`public_name_taken`, an audit
record), never in the preflight.

Operator action: none.
