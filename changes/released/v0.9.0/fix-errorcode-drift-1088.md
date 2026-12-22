---
kind: fix
upgrade: [protocol]
---
The `/v1` contract (`api/openapi.yaml`) now lists every error code mgmt
answers (issue #1088). `ErrorCode` gains `no_rollback_target` and
`bundle_pruned`, the two refusals of `POST …/rollbacks` (`tw rollback`), and
its description table gains rows for five codes its enum already listed.
`POST /v1/objects` documents the `410 delegation_invalid` it answers for a
spawn whose parent is no longer live (`Tw-Error: delegation_invalid`, no
`tombstone`) beside `410 killed`. `docs/errors.md` has entries for the ten
mgmt codes that had none, so their `doc_url` led nowhere:
`audit_key_required`, `audit_object_foreign`, `bad_host_sig`,
`container_quota_exceeded`, `public_ingress_not_allowed`,
`registry_unavailable`, `service_api_failed`, `tier_unavailable`,
`too_many_secrets` and `unknown_secret`; its `service_conflict` entry now
covers mgmt's meaning (a Tailscale Service name that is taken) too. mgmt
answers exactly what it answered before.

Operator action: none. A client generated from the spec that switches on
`ErrorCode` can now name the two rollback codes.
