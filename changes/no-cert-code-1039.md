---
kind: fix
upgrade: [protocol]
---
`tw_platform_api_errors_total` no longer counts the hosts' certificate
lookups of callers that aren't tailworks objects, such as a person's
device or a CI runner (issue #1039). Each such caller used to add one
`404 not_found` per host every 2 s, so the lookups were the top "API
error" on a healthy tailnet and hid real `not_found`s. mgmt now answers
that lookup with its own code, `404 no_cert` (`docs/errors.md`), which
the metric skips. The platform dashboard's "API errors / s by code"
panel says so.

Operator action: none. The answer is still a 404, so a host from before
this release reads `no_cert` as "not an object", as it read `not_found`.
A new host against an older mgmt gets `not_found` and reads it the same
way. Until mgmt is upgraded, the metric still counts those lookups as
`not_found`. If an alert or dashboard of yours filters out
`tw_error_code="not_found"` to hide them, it can stop doing that.
