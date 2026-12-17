---
kind: fix
upgrade: [protocol]
---
The `AuditKind` enum in `api/openapi.yaml` now lists `promote`, the kind mgmt
has recorded for `tw promote` since ADR-048. With mgmt enforcing the spec on
every request, `GET /v1/audit?kind=promote` would otherwise be refused
`400 bad_request`.
