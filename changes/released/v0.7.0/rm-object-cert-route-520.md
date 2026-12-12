---
kind: breaking
upgrade: [protocol]
---
`GET /v1/objects/{id}/certificate` is removed. It was deprecated in 0.6.0 and
returned the same node certificate as
`GET /v1/certificates/{stableNodeID}?tenant=`, the route hostd and the admin
UI use. It now answers 404, and the `not_ready` error code, which only this
route sent, is gone. This removal skips ADR-041's two-release wait, by
maintainer decision (#520).

Operator action: scripts that still call `GET /v1/objects/{id}/certificate`
must read the object's `stableNodeID` and `tenantID` (`GET /v1/objects/{id}`)
and call `GET /v1/certificates/{stableNodeID}?tenant=<tenantID>` instead.
