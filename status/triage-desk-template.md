Last update: 2026-12-10 06:30 PT. New `triage-desk` template (D1 + LLM agent + human approval).

## What's built

- `js/packages/create-tailworks/templates/triage-desk`: a support inbox.
  An LLM agent (`src/agent.ts`) triages tickets in a tool-use loop: read
  tools run at once, `classify_ticket` applies on its own, and
  `propose_reply` / `propose_refund` / `propose_escalation` only store
  pending proposals. A person approves, edits or rejects each one on the
  page; the decision and its effect run as one D1 batch, recorded with the
  caller's tailnet login (`getCaller`). Tagged nodes can't decide; whoever
  filed a ticket can't approve its refund; refunds above what's left on the
  order are refused in code at proposal and at approval.
- A Generate button (`src/generate.ts`) has the model write demo tickets
  through a forced tool call (`tool_choice`).
- `src/model.ts`: a `fetch` to the gateway's `/v1/messages` (Anthropic
  Messages API), passing reasoning models' thinking blocks back each turn;
  a scripted mock when `vars.LLM_URL` is empty. `LLM_MODEL` / `LLM_MODELS`
  are the models the page offers. An optional `LLM_API_KEY` secret is sent
  as `x-api-key`.
- The first template that uses D1: `migrations/0001_schema.sql`,
  `0002_seed.sql`; `tw dev` applies them, `tw d1 migrations apply` after a
  deploy.
- Registered in `cmd/tw/templates.go`, `TestTemplateTests`,
  `scripts/ci-tarball-check.sh`, the create-tailworks README and
  package.json, the `tw-scaffold` skill and `docs/README.md`.

## Tests

- `go test ./cmd/tw -run 'TestTemplateTests/(triage-desk|static-site)$|TestInitTemplatesTable|TestInitList|TestCreateTailworksRenamesLikeInit|TestHelp'`: ok
  (the template's 8 `npm test` tests under `tw dev --env test`).
- `sh scripts/templates-typecheck.sh triage-desk`: ok (npm install, tsc --noEmit, tw types --check).
- `tw init <dir> --template triage-desk` + `tw dev <dir> --once`: smoke status 200;
  the workload, package and `tag:tw-wl-*` tag follow the directory name.
- By hand, before it became a template: deployed to a real tailnet with
  Aperture, triage and ticket generation through `/v1/messages` worked with
  an OpenAI and a DeepSeek model (tool use, forced `tool_choice`, DeepSeek's
  thinking blocks across turns).

## Gaps

- No automated test against a real gateway (needs a tailnet and Aperture).
- The agent runs inside the triage request (a few model turns, ~5 to 15 s);
  a long run would be better as a Workflow or a Durable Object alarm.
