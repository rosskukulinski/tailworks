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

Crash inputs from 12-13 to 12-16 for those two targets are committed as seeds. The 12-15 and 12-16 nightlies
(master unchanged at 4ba267b1) failed the same jobs for the same causes, plus two new findings, each needing a decision:

- `hostd/bundle FuzzParse` (12-16): `bundle.Parse` accepts any workload name; the harness assumes it refuses
  invalid ones. #1129 (needs-decision). FuzzParse is on the `scripts/fuzz.sh` skip list with #1129 until it is
  decided; its crash input is not committed.
- `e2e-dataplane-cron` C1 (12-15 only): a planned move within a heartbeat of a cron run reruns that minute on the
  new host (the C-F4 gap, without a clock step). #1130 (needs-decision). Not fixed here.

## Tests

- `make lint`: pass
- `make test`: pass on 12-14. On 12-16, one failure unrelated to this branch: `hostd` TestPublicHTTPSRequired (connection refused after ready, filed as #1131). `go test ./hostd/` then passed, and the test alone passed 3 of 3.
- `make e2e-coldid`: pass
- `make e2e-observability`: pass
- `make e2e-dataplane-deploys` (deploys-mixed, seed of the day): pass, V1-V6 all ✓
- `TW_FUZZ_STRICT=1 go test ./internal/auditfmt/ ./netd/publicip/` with the crash seeds: pass
- `FUZZ_TIME=1s FUZZ_SHARDS=3 FUZZ_SHARD={0,1,2} sh scripts/fuzz.sh` (strict): 68 passed, 0 failed, 1 skipped (FuzzParse, #1129)

Not done: the other build-tagged e2e suites weren't checked for the same drift. They all passed in this
nightly, so none sends a request the validator refuses on the paths they cover.
