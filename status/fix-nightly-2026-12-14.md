# fix-nightly-2026-12-14

The nightly run on 2026-12-14 (run 49245276677, master 4ba267b1) failed five jobs. Three were e2e drift after #1083
(mgmt enforces api/openapi.yaml on requests) and two were fuzz harness oracle bugs (#1075).

| Job | Cause | Fix |
| --- | --- | --- |
| e2e-coldid | deploy without a `bundle` (now required) | send a minimal bundle |
| e2e-observability | `errors=1` (spec boolean takes only `true`) | send `errors=true`; the CLI already sends `true` via the generated client |
| e2e-dataplane-deploys | `kind=promote` not in the `AuditKind` enum, though mgmt records it (ADR-048) | add `promote` to the enum; `make api` |
| fuzz 0: FuzzAllowlistEntry | oracle read `AllowsPort(x, 0)` as port 0; 0 means any port | check only real ports |
| fuzz 1: FuzzDescribe | oracle flagged `%!` that came verbatim from the input | check only when no input carries `%!` |

Crash inputs (including Dec 13's FuzzDescribe 864a32955eb36a18) are committed as seeds.

## Tests

- `make lint`: pass
- `make test`: pass
- `make e2e-coldid`: pass
- `make e2e-observability`: pass
- `make e2e-dataplane-deploys` (deploys-mixed, seed of the day): pass, V1-V6 all ✓
- `TW_FUZZ_STRICT=1 go test ./internal/auditfmt/ ./netd/publicip/` with the crash seeds: pass

Not done: the other build-tagged e2e suites weren't checked for the same drift. They all passed in this
nightly, so none sends a request the validator refuses on the paths they cover.
