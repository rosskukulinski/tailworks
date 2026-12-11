Last update: 2026-12-10 07:00 PT. README step 3 deploys Cloudflare's to-do-list-kv template (#739).

## What changed

`README.md`, `### 3. Deploy an app`: after the hello `curl` / `tw logs`
block, a bold-lead-in passage that clones `cloudflare/templates`, builds
`to-do-list-kv-template` (`npm ci --legacy-peer-deps && npm run build`) and
runs `tw deploy`, with links to docs/wrangler.md and docs/COMPAT.md#kv.

The URL is `http://tw-to-do-list-kv-template.<tailnet>.ts.net/`, without the
`-<id>` the issue had: since #735 a workload's node is `tw-<workload>`, and
that is what `tw deploy` printed. The hello line above it still says
`tw-hello-<id>`; that's out of this issue's scope.

## Verified

tw 0.6.0-dev at a9507862 (master c9d56291 + this change), npm 11.6.2,
node v25.1.0, cloudflare/templates at 9674298.

- From an empty directory, the passage's commands as written: clone, `npm ci
  --legacy-peer-deps && npm run build` (exit 0), then `tw deploy` in a
  terminal, answering `y` to the policy prompt. Deployed in 2.2s.
- Against a hermetic Headscale tailnet: a private copy of
  `scripts/demo-headscale.sh` with its container names and port changed
  (`tw-demo-hs-739`, `laptop-739`, 18739), so it didn't collide with another
  agent's `make demo-test`. Not committed.
- From the tailnet client container: `GET /` → `302 Location: /<new list>`;
  a form POST (`intent=create`, `text=…`) to `<list>?index` → 200; a reload
  of the list shows the item; another list doesn't.
- `make lint-docs test-docs`: pass.
