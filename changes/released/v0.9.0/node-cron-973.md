---
kind: feature
upgrade: []
---
Node runtime: cron triggers (issue #973). A `"runtime": "node"` app declares
Vercel-style path crons in `tailworks.jsonc` `node.crons`
(`[{"path": "/api/cron", "schedule": "0 3 * * *"}]`). On each schedule the
host sends `GET <path>` to the app, with the same delivery rules as
`scheduled()` triggers: only the active host with a fresh heartbeat, at
most once a minute, no overlap, a 15-minute limit. The request carries a
signed cron header; `getCron(req)` in `@tailworks/node` verifies it and
returns `{schedule, path, scheduledTime}`, and `requireCaller` refuses it.
A 2xx answer is `ok`; any other status is logged as `exception`.
`tw dev --test-scheduled` runs one on demand. A Node bundle with
`wrangler.jsonc` `triggers.crons` is still rejected, now with a pointer to
`node.crons`.
