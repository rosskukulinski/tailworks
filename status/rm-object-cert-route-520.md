Last update: 2026-12-10 PT. #520 step 2: GET /v1/objects/{id}/certificate removed (maintainer skipped ADR-041's two-release wait).

## Done

- Spec: deleted the path and `GetObjectCertificate`; `not_ready` (its only
  emitter) dropped from the `ErrorCode` enum and table. `make api`.
- Deleted the handler (`mgmt/v1.go`), `mgmt/deprecated_routes.go` and its
  test, the `hostd/fakemgmt/drift_test.go` allowlist entry, and `not_ready`
  in `docs/errors.md`.
- ADR-041 Deprecation bullet: dated note that this removal skipped N+2.
- `changes/rm-object-cert-route-520.md`: kind `breaking`, upgrade `[protocol]`.
- No remaining callers: hostd, netd, CLI, templates, JS and the admin UI use
  `GET /v1/certificates/{stableNodeID}`.

## Tests (after merging origin/master)

- `make lint`: ok. `make changes-check`: ok (needs `protocol`).
- `make test` (offloaded to mbp): all ok except two `cmd/tw` tests,
  `TestUpgradePlanGolden` and `TestResolveDevPort` (port in use), neither
  touched here; both pass locally with `-count=1`.
- `make e2e-upgrade`: ok.
- `go test ./hostd/fakemgmt/ ./mgmt/ui/ ./mgmt/`: ok.
