Last update: 2026-12-20 19:00 PT. Certificate lookup answers 404 no_cert, which the API error metric doesn't count (#1039).

# no-cert-code-1039

## What changed

hostd asks mgmt for the node certificate of each caller (`GET
/v1/certificates/{stableNodeID}`, `mgmt/obo.go` `NodeCert`) to learn
whether it is a tailworks object. For a caller that isn't one (a person's
device, a CI runner) mgmt answered `404 not_found`. hostd caches that for
2 s (`certNoCertTTL`, #331), so every such caller added one counted API
error per host every 2 s. It was the top `tw_platform_api_errors_total`
series on a healthy tailnet.

The maintainer chose option 1 of the issue:

- mgmt answers `404 no_cert` there (`mgmt/obo.go`).
- `sliMetrics.apiError` (`mgmt/metrics_sli.go`, called from `writeErr`)
  skips `no_cert`. The metric's help text says so.
- hostd (`hostd/mgmtapi/client.go` `NodeCert`) maps `no_cert`,
  `not_found` and any other 404 to `ErrNoCert`. `CodeNoCert` is added in
  `hostd/mgmtapi/types.go`. `hostd/fakemgmt` answers `no_cert` too.

Compatibility during an upgrade, both ways:

- New mgmt, old hostd: the answer is still a 404, and old hostd mapped any
  404 to `ErrNoCert`. Old hostd's `result` decodes the code as a plain
  string, so it doesn't refuse an unknown code.
- Old mgmt, new hostd: `not_found` (a 404) is still `ErrNoCert`.
- Until mgmt is upgraded, the metric still counts the lookups as
  `not_found`. The release note says so.

Docs: `api/openapi.yaml` (`ErrorCode` table and enum, the lookup's
description and its own 404 response with a `no_cert` example; `make api`
regenerated the three generated files), `docs/errors.md#no_cert`,
`docs/observability.md` (the metric's row), and the platform dashboard's
"API errors / s by code" panel description. Release note:
`changes/no-cert-code-1039.md` (`kind: fix`, `upgrade: [protocol]`).

Tests added:

- `mgmt/nocert_metric_test.go` `TestNoCertNotCounted`: three lookups for
  a node that isn't an object get `404 no_cert`, and `/metrics` has no
  `no_cert` series, while a real `not_found` is still counted.
- `hostd/mgmtapi/nodecert_test.go` `TestNodeCertNotAnObject`: `no_cert`,
  `not_found` (older mgmt) and another 404 are `ErrNoCert`, but `410
  killed` and a 500 aren't.
- `e2e/observability`: mgmt's `/metrics` has no `no_cert` series after a
  non-object caller has called the workload.
- `mgmt/rt_test.go` and `mgmt/authz_test.go` now expect `no_cert`.

## Tests

- `make lint test`: ok.
- `make e2e-observability`: ok.
- `make e2e-upgrade`: ok. Its "previous release" is this tree stamped
  0.0.1, so it doesn't exercise an old hostd against this mgmt.
  `TestNodeCertNotAnObject` covers the wire compatibility instead.
- `make e2e-multimgmt` (local Docker; mbp was unreachable): every
  scenario passed except `TestMM_S5_PostgresRestart`, whose I8 counted
  1231 `503 store_unavailable` answers just outside the declared Postgres
  outage (3.45%). The scenario makes no certificate lookups, and no_cert
  is a 404, not a 5xx. Rerun alone (`MM_RUN=TestMM_S5_PostgresRestart`):
  passed, 0 failures outside the outage.
- After merging `origin/master`: `make lint test` again, see the PR.
