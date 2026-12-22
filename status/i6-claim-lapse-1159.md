Last update: 2026-12-21 PT. e2e-multimgmt I6 waits out a SIGKILLed replica's device-delete claim (#1159).

## What failed

Nightly 2026-12-21 (run 50760351474, `df8133e0`): `TestMM_S7a_SimultaneousColdStart`
failed I6 with one device left (`n-lookupagent-tovoljjqxy`); every other
invariant and scenario passed. It was the first `e2e-multimgmt` failure in
27 nightlies.

From the run's `multimgmt-results` artifact:

- 08:40:27.007: the kill went to r0 (attempts `r0:0`, `r2:0`, then
  `r1:410 killed`, so r0 had committed it).
- 08:40:27.013: S7a SIGKILLed all three replicas.
- The harness runs with `-device-delete-delay 0`, so `Kill` deletes the
  device inline: commit (`device_delete_at = now`), claim (moves it to
  now + `DeviceDeleteClaimTTL`, 2 min), API call, outcome. A death before
  the claim is swept within a reap interval (2 s), so r0 died holding the
  claim. The claim lapsed around 08:42:27, but I6 ran at 08:41:29.

## Fix

The product is behaving as F20 designed it (see `e2e/multimgmt/LEDGER.md`,
"F20"); the oracle read I6 once and too early. `i6LeftDevices`
(`e2e/multimgmt/i6oracle_test.go`) re-reads I6 until no device is left or
the last SIGKILL + `mgmt.DeviceDeleteClaimTTL` + two reap intervals has
passed. A clean run doesn't wait; a delete that never happens still
fails. The I6 evidence now says how long it waited.

## Tests

- `go vet -tags e2emultimgmt ./e2e/multimgmt/`: ok.
- `make changes-check`: ok (no upgrade-relevant paths).
- `make lint test` (mini): lint ok; test-go had one failure outside this
  change, `hostd/vm` `TestAcceptCtlConnCap` (connection reset while the
  machine's load average was ~30). It passed `-count=5` on its own.
- `make e2e-multimgmt` (mbp): ok, 41 PASS, 0 FAIL in 1403 s; I6 ok in all 11 scenarios with "waited 0s" (clean runs pay nothing).
