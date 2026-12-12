Last update: 2026-12-12 PT. #838: no telemetry config requests for stopped workloads; deny audit text never `<nil>`.

# telemetry-skip-stopped (#838)

## What changed

- `hostd/telemetry.go`: `exporter.refresh` skips the `TelemetryGrant` call
  when the workload isn't live (`telemetryLive`: a live status, or an
  instance still serving after a failed redeploy) and drops the exporter's
  client (`set(nil)`). An undeployed workload kept its old epoch, so
  `refreshAll` asked mgmt with it every minute and mgmt audited a
  `deny lease_lost` each time. A redeploy at a new epoch fetches again
  (`workloadStarted`). The exporter and the `h.workloads` entry stay (#835).
- `mgmt/telemetry.go`: `ReleaseTelemetry`'s refusal audit carries a
  `message` ("telemetry config refused: lease not held at epoch N").
  Refusals from a host still holding a live workload are still audited.
- `internal/auditfmt`: a `deny` record without a message renders as just
  its code, not `<code> <nil>` (covers the other deny sites that pass no
  message, such as secrets, stores and queues).

## Tests

- New `TestTelemetryStoppedWorkloadNotRefreshed` (hostd, fake mgmt via
  httptest): deploy, undeploy, 3 × `refreshAll` with no grant call, redeploy
  at epoch 2 fetches again. Fails without the fix (`[1 1 1 1]`).
- `TestTelemetryRelease` (mgmt) checks each deny record's text; `TestDescribe`
  (auditfmt) covers a deny with and without a message.
- `make lint`: ok. `make changes-check`: ok (no upgrade-relevant paths).
- `make e2e-observability`: PASS (`TestObservabilityHermetic`).
- `make test`: see the PR's Tests section.
