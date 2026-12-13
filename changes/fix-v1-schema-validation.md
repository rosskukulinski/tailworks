---
kind: security
upgrade: [protocol]
---
mgmt now enforces `api/openapi.yaml` on every `/v1` and `/mcp` request
before any handler runs (issues #970 and #1045). The generated server bound
parameters as plain strings and each handler's own decode was the whole
check, so the spec's path and query parameter patterns, enums and bounds,
`required` fields and `additionalProperties: false` were documentation: a
request the spec forbids could reach a handler, be accepted with its
unknown fields silently dropped, or be refused with a code the spec did not
list. The request validator (kin-openapi, compiled once at startup) now
answers such a request `400 bad_request`, with a message naming the
parameter (`parameter "limit" in query: minimum: got 0, want 1`) or the body
path (`request body at "/tiers": property "tiers" is missing`), never the
value. It runs after authentication and the role gate, so a caller the gates
refuse still learns nothing from it. A JSON body needs its `Content-Type`
(`application/json`, or `application/merge-patch+json` for PATCH), as every
shipped client sends. Two bodies are not schema-checked, their parameters
are: the release artifact upload (raw bytes) and the stores' journal append,
the hot write path, whose handler enforces its own limits (checking a 1 MiB
append would cost a third of the handler's time). `Host.tiers` is never
`null`, and the four operations that proxy to a host (`GetWorkloadLogs`,
`DecideApproval`, `QueryD1`, `ExportD1`) list their `502 host_unavailable`.

Operator action: none for `tw`, hostd and the console, which already send
spec-valid requests. A hand-written client that sent a field the spec does
not know, a wrong-case field name, an out-of-range value or a JSON body
without a `Content-Type` now gets `400 bad_request` telling it what was
wrong; a few inputs the spec forbids that used to get a handler's own code
(`immutable_field` for a tenant patch of `tailnet`, `mint_mode_removed` for
`wifClientID`, `release_artifact_path`) are refused as `bad_request` before
the handler. A journal append keeps its handler's `store_limit`.
