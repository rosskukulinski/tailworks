# api-client-scope-518

Issue #518: generate the Go client only for the operations hostd/mgmtapi and
hostd/upgrade.go call.

## Done

- `api/oapi-codegen.client.yaml`: `include-operation-ids` with 32 entries,
  one per line, sorted (re-derived from master: every operationId referenced
  as `v1.<Op>…` or `….V1().<Op>…` in `hostd/mgmtapi/*.go` and
  `hostd/upgrade.go`; matches the issue's 31 plus `GetWorkloadLogs`). Dropped
  the now-redundant `exclude-tags`. Header comment updated.
- `api/openapi.yaml` description: the generated client is "the client
  `hostd/mgmtapi` wraps (used by tw-hostd and, for `tw logs`, by the CLI)";
  `make api` regenerated `docs/contracts/mgmt-api.md` and `client.gen.go`.
- `hostd/mgmtapi/clientops_test.go`: `TestClientOperationsDrift` parses
  those files with go/ast and fails when a referenced op is missing from the
  include list, or when a listed op is unused, unknown to the spec, or out of
  order. Mutation-checked (added a stale and an unknown entry, removed a used
  one: all three reported).
- AGENTS.md rule 2: one note that a new client call needs an entry there.
- `changes/api-client-scope-518.md` (`make changes-check` asks for `protocol`
  because `api/openapi.yaml` changed; description text only).

client.gen.go: 44,137 lines / 1,777,338 bytes before, 16,606 lines /
692,112 bytes after.

## Tests

PR #673.

- `make lint`: pass. `make api`, `go build ./...`: pass.
- `make test` (mbp runner): one failure, `TestCLISingleProcess` (kill/agent
  flow, unrelated to the client); it passed on a local rerun, and CI `test`
  and `ci-ok` passed on PR #673.
- Skipped `make e2e-upgrade`: only the spec's description text changed.
