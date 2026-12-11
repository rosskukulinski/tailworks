Last update: 2026-12-10 PT. Issue #325, the maintainer's decision: README claim narrowed, Workers AI examples run with a scripted `env.AI`, nightly opens one bot PR with the regenerated tables.

## What changed

1. **README claim.** Line 11 no longer says "Agents SDK agents, MCP servers
   and Vercel AI SDK agents run unmodified". It now says what the upstream
   tables measure: the Agents SDK's core and `AgentWorkflow`, and MCP
   servers, run unmodified; an mcp-handler route needs a Worker entry that
   mounts it; Vercel AI SDK agents run in a Worker or an object, but none of
   the AI SDK's own examples targets Workers. The links to the tables stay.
   COMPAT.md's `agents-sdk` row now says the examples that need only Workers
   AI run with a scripted `env.AI`. The README's at-a-glance rows already
   agreed ("no `subAgent()` or `env.AI`"), and nothing else (docs/, the
   demo, the npm READMEs) claimed more.
2. **Workers AI examples.** `e2e/compat/aimodel.go` is a scripted `env.AI`
   added by the harness, outside the example's code: a Worker entry
   (`tw-compat-ai-entry.js`) that re-exports the example's entry unchanged,
   with each class the platform constructs (named per row) and the default
   export wrapped so their `env.AI` is the stub, plus wrangler.jsonc's `main`
   pointed at it (`Project.Main`). `run()` returns a fixed chat completion
   (an object that fits the schema for a JSON-schema request, a fixed vector
   for an embedding). `src/` is untouched. The rows (`e2e/compat/upstream_ai.go`)
   are published as **pass with change (scripted model)**
   (`Project.ScriptedModel`). The Vercel AI SDK rows, whose OpenAI calls were
   already answered by a stub, get the same label. A failing row now shows its
   Changes too.
   - Pass with change (scripted model), under `tw dev`: `a2a`,
     `codemode-browser`, `context-overflow-recovery`, `dynamic-tools`,
     `mcp-rpc-transport`, `resumable-stream-chat`, `structured-input`,
     `think-submissions`, `vue-chat`, `web-fetch-lab`, `web-research`.
   - Fail: `think-workflows` (#816, needs-decision): workerd's engine ends
     the run during `step.waitForEvent` (`WorkflowAbortedError`), and
     `ThinkWorkflow` catches that as a prompt timeout.
   - Still not run, each with its reason: `agents-as-tools`,
     `multi-ai-chat` (sub-agents); `chat-sdk-messenger`, `think-chat-sdk`
     (messenger bots); `auth-agent` (GitHub OAuth app); `deploy-churn` (a
     redeploy harness for Cloudflare, Anthropic key).
   - The decision says to leave `examples/next/*` and the AI SDK's
     `fastify`, `nest` and `mcp` as not run. Since the issue was written,
     d2d1ded8 ran them: 9 of the `next/*` examples pass and the AI SDK ones
     have recorded results (fail, not tailworks gaps). They stay as they are;
     the remaining `next/*` rows are not run with their reasons.
3. **Tables that refresh.** `.github/workflows/nightly.yml` gets a
   `compat-tables` job after the suites: it downloads the e2e-compat-dev
   results artifact and runs `scripts/compat-tables-pr.sh`, which runs
   `compatreport` (`make compat-upstream`) and, when a result changed (or
   only the date moved and the committed run is 7+ days old, or a bot PR is
   already open), force-pushes branch `bot/compat-tables` and opens or edits
   the one PR. It never pushes to master. The job has the write token, and
   the suite job (which runs upstream code) still doesn't. It uses the
   `COMPAT_PR_TOKEN` secret when set (so CI starts on the PR); otherwise
   `GITHUB_TOKEN`, and the PR body says to close and reopen the PR or
   `gh workflow run ci.yml --ref bot/compat-tables`.

## Setup Ross needs to do (not in the repo)

- Secret `COMPAT_PR_TOKEN`: a fine-grained personal access token (or a
  GitHub App installation token) limited to this repository, with
  **Contents: read and write** and **Pull requests: read and write**
  (Metadata: read is implied). Without it the job still works with
  `GITHUB_TOKEN`, but CI doesn't start on the bot PR by itself.
- For the `GITHUB_TOKEN` fallback to open the PR: Settings → Actions →
  General → "Allow GitHub Actions to create and approve pull requests".

## Tests

See the PR body for the commands and results.
