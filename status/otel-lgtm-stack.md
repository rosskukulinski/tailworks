# otel-lgtm-stack: an OpenTelemetry stack and dashboards for tailworks

## What it is

`deploy/observability/`: a Tailscale sidecar (`tag:otel`) and
`grafana/otel-lgtm:0.43.0` sharing a network namespace, with tailworks'
Prometheus config (OTLP resource attributes promoted, `/metrics` scrape
via file_sd), two provisioned Grafana dashboards, alert rules, a demo
workload (`demo/`) and `sandbox.sh` (Headscale in Docker → `tw up` →
stack → demo → export → load → check).

## Validated end to end (2026-12-12, Headscale sandbox on macOS/OrbStack)

- Scrape: Prometheus in the stack resolves MagicDNS through the sidecar
  and scrapes `tw-mgmt:9464` (`up` = 1).
- OTLP export from the workload's own node to `otel.<tailnet>:4318`:
  metrics land as `job="<tenant>/<workload>"` with `tw_tenant_id`,
  `tw_workload` labels; logs land in Loki (`tw.request`, `tw.invocation`,
  console lines, all with `trace_id`); traces land in Tempo.
- Every panel of both dashboards checked in a browser against
  `otel-demo` load (requests, 4xx/5xx, exceptions, DO fetch + RPC,
  allowed and refused egress).
- `sandbox.sh up` from nothing to all four signals checked: 81 s.

## Findings

- **Fixed here:** `tw_do_wakeups_total` never counted plain DO classes.
  The runtime's constructor `ensure` (js/packages/tailnet/src/runtime.ts)
  didn't send `wake: true`; only the facet Host path did, and the unit
  test only asserted the facet class. Test now asserts `Plain` too (fails
  without the fix).
- **Filed, not fixed:** `tw_platform_api_errors_total{tw_error_code="not_found"}`
  counts hostd's node-certificate lookups for callers that aren't objects
  (a person's device): one 404 per caller per 2 s (`certNoCertTTL`). On a
  healthy tailnet it's the dominant "API error". Issue #1039
  (needs-decision); the dashboard panel's description names it.
- Headscale refuses `--advertise-tags` from a node with a tagged pre-auth
  key ("requested tags are invalid or not permitted"); documented in the
  README and `.env.example`.
- OTLP counters start at the export's start, so the two sources (OTLP vs
  scrape) differ in absolute value; the dashboard uses rates and makes
  the user pick one source to avoid double counting.

## Not covered

- Real Tailscale tailnet (only Headscale): the policy snippet and OAuth
  key path for Tailscale are documented, not exercised.
- Linux Docker host (only OrbStack on macOS).
- Alert rules are validated by promtool and load in Prometheus; none was
  driven to firing.

## Tests run (2026-12-12, mini)

- `make lint`: pass.
- `make test`: pass; `test-go` now includes `./deploy/...` (the dashboard/alert
  drift tests and the new `Plain` wakeups assertion; that assertion fails
  without the runtime fix).
- `make e2e-observability`: pass.
- `make templates-typecheck test-sdk` (js/packages/tailnet changed): pass.
- `promtool check rules alerts.yaml`: 9 rules, pass.
- `deploy/observability/sandbox.sh up` + `check`: all four signals in 81 s;
  both dashboards inspected in a browser.

## Docs and example dashboards (second pass)

- `docs/observability.md` has a **Dashboards** section: screenshots
  (`docs/assets/observability/`), the bundled-stack quick start, and what
  your own Prometheus (job `tailworks`, OTLP name translation, promoted
  `tw.tenant.id`/`tw.workload`), Loki (OTLP, `trace_id` derived field) and
  Tempo need for the dashboards to work.
- Dashboard fixes found while taking the screenshots: the "All" value is
  `.+` (Loki rejects a selector whose matchers all match empty); log
  panels `keep` only the useful fields; wakeups are per 5 min; counters
  that start absent say "none" instead of "No data".
- `make test` rerun after the master merge: one failure,
  `TestCronTriggers/EgressFromWorkloadNode` (2 s cron timeout under load;
  passes 3/3 alone; unrelated). Filed #1054 (agent-ready). Everything else
  passed, including `deploy/observability`.
