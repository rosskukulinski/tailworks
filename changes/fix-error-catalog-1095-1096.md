---
kind: security
upgrade: [protocol]
---
mgmt no longer passes a host's own error code on to `/v1` when it proxies a
decision (`tw approve`, the admin UI's approvals; issue #1096). Before,
`POST …/approvals/{workflow}/{instance}` answered whatever code the host
running the Workflow, or the workload's code behind it, returned, with the
host's status and message: codes outside the `ErrorCode` enum, and text the
approver read. Now mgmt passes on only the decision path's codes, each at its
own status: `bad_request`, `cap_missing`, `no_identity`,
`approval_not_pending`, `unknown_object` as `404 not_found`, and
`upstream_unavailable` (new in `ErrorCode`, and a `503` response on that
route: the workload has no running instance on its host, and the approval
stays pending). Any other answer is `502 host_unavailable`, its message naming
the host's status and code but not its text. `tw` now escapes an error's
code, fix lines and trace ID as it did its message, and `tw approve` an
approval's status.

`docs/errors.md` has entries for the hostd, netd and SDK codes it lacked
(issue #1095): `bad_secret_name`, `capacity_exhausted`,
`container_not_running`, `container_running`, `container_start_failed`,
`create_not_admitted`, `exec_failed`, `header_too_large`, `not_listening`,
`not_public`, `payload_too_large`, `public_create_denied`,
`public_name_taken`, `public_request`, `quota_unavailable`,
`request_timeout`, `secrets_unsupported_tier` and `upgrade_not_allowed`.
`host_unavailable` is `502` from mgmt (the entry said `503 · cli`), and the
`no_logs` and `rate_limited` entries name every component that answers them.
A test that `make test-docs` runs now fails when a code mgmt, hostd, netd or
the SDK answers has no entry, or an entry has no When or Fix.

Operator action: none. A client generated from the spec that switches on
`ErrorCode` can now name `upstream_unavailable`.
