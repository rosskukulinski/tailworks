Last update: 2026-11-29 05:00 PT. Nightly red since 2026-11-27: e2e-compat-dev pinned httpx; two one-off chaos failures filed (#665, #666).

## Nightly failures 2026-11-27 … 2026-11-29 (#663)

- **e2e-compat-dev, every night since 11-27:** `py-sync-http-clients` `GET /sync` → 500,
  `httpx.ConnectError: [Errno 50] Protocol not available`. The example asks for `httpx>=0.28.0`
  with no lockfile; httpx 0.29.0 reached PyPI on 2026-11-26 15:58 UTC and has no Pyodide build, so
  `pywrangler sync` vendors the plain wheel (sockets) instead of Pyodide 0.28.3's httpx 0.28.1
  (jsfetch transport). Not a tailworks gap. Fix: a `uv add --no-sync httpx==0.28.1` build step
  before `uv run pywrangler sync` (`e2e/compat/python.go`), listed in its Workarounds. Local runs
  passed only because `~/.cache/tailworks-compat` held a copy prepared on 11-24.
- **e2e-dataplane-cron, 11-29 only:** checker bug after a clock-forward fault at the end of the run → #665 (agent-ready).
- **e2e-dataplane-r2, 11-28 only:** real race, a get 500s when a key is overwritten twice during one slow backend read → #666 (needs-decision).
- 11-26's failures (e2e-headscale, test-node) were fixed by #664.

## Tests

- `TW_COMPAT_CACHE=<fresh> TW_COMPAT_ONLY='^py-sync-http-clients$' go test -tags e2ecompat -run TestCompatDev ./e2e/compat/...`: FAIL before (reproduces the 500), PASS after.
- `make e2e-compat-dev`: PASS (45 PASS, 5 XFAIL).
- `make lint`, `make changes-check`, `make compat-upstream-check`: ok.
