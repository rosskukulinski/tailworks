Last update: 2026-12-10 09:00 PT. Tailscale Services by default (#750): replicas > 1 and the mcp template.

## What's built

- `mgmt/servicedefault.go`: `TwConfig.ServiceDefaulted()` (tailnet.service
  absent or null and `replicas` > 1). `TwConfig.ServiceName` returns
  `svc:<workload>` then; explicit `false` opts out, `true`/a name as before.
  The rule is in mgmt only, so `tw deploy`, `tw policy` (both through mgmt's
  dry run) and the deploy agree.
- Headscale: `applyTeamService` skips a defaulted Service (no error); an
  explicit `tailnet.service` is still `profile_unsupported`.
- A replicas bundle without `tailnet.tags` gets no default (checkReplicas's
  own error, not tailnet.service's).
- Missing Services scope on a defaulted Service: `service_api_failed` with
  `"service": false` appended (`serviceDefaultFix`). Unapproved preflight:
  `tw deploy`'s fix adds the same opt-out (`cmd/tw/servicedefault.go`).
- `tw deploy` prints a line after `✓ service`: "(default for replicas > 1;
  `tailnet.service: false` turns it off)".
- `mcp` template: `"service": true`; policy comment grants the cap on
  `svc:mcp`. `ai-agent`: its service binding dials the workload node
  (`mgmt/servicebind.go` returns the entry node's MagicDNS), so the README
  grant stays on `tag:tw-wl-mcp` and says why; `MCP_URL` example is
  `http://mcp/mcp`, with the note that through the Service the grant must
  name `svc:mcp`.
- `tw init` on a Headscale state dir drops the template's `"service": true`
  line (`cmd/tw/initservice.go`). Not in the issue: without it, the mcp
  template can't deploy on Headscale (explicit Service is refused) and the
  launch demo (`make demo-test`, Headscale) breaks.
- Docs: services.md "When tailworks adds a Service by default",
  tailworks-jsonc.md (`replicas`, `service` rows), demo.md (Services ›
  Write), mcp/ai-agent READMEs, tw-scaffold skill row.
- Tests' harnesses: cliflow and e2e/oauth set the mcp app's `"service":
  false` (the scenario calls it at its node; tailnet 1's client may lack the
  scope); the cmd/tw and hostdtest fake Tailscale APIs serve Service
  definitions; the agent eval adds the autoApprovers entry the hint asks for;
  e2e/dataplane r2 replicas set `"service": false`.

## Tests

- `go test ./mgmt -run 'TestServiceDefault…'` (new: resolution table,
  Headscale, team prefix, replicas: 2 deploy creates svc:web and both
  replicas' assignments carry it, opt-out fix text): pass
- `TestTemplateTests/(mcp|ai-agent)`: pass
- `sh scripts/templates-typecheck.sh mcp ai-agent`: ok
- `make demo-test`: PASS
- `make e2e-headscale`: ok; `make e2e-placement`: ok
- `make lint`, `make test`, `make test-sdk`: see the PR

Not run: e2e-svc, e2e-oauth, e2e-mac (real tailnet / credentials).
