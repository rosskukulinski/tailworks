---
kind: fix
upgrade: []
---
A deploy request that names its `namespaces` and whose bundle has a
`tailworks.jsonc` that can't be read is now refused with `400 bad_bundle`
naming the file by both the dry run (`POST /v1/deployments?dryRun=true`)
and the deploy, as it already was without `namespaces` (issue #1089).
Before, the dry run answered 200 for it. The deploy refused a syntax error,
but went ahead without the whole file when a field only mgmt reads had the
wrong type (for example `"replicas": "two"`), so the file's Service, public
routes, replicas, placement and spawn limits were ignored. A bundle with no
`tailworks.jsonc` still deploys when the request names its `namespaces`.
`tw` never sends `namespaces`, so only direct API clients see a change.
