# fix-e2e-real-bundle

`make e2e-real` failed in the v0.9.0 release rehearsal (run 51189094317,
job `tailnet`):

    mgmt_real_test.go:218: POST /v1/deployments → 400 {"code":"bad_request","message":"request body at \"/bundle\": property \"bundle\" is missing", ...}
    --- FAIL: TestMgmtRealMintJoinKill

mgmt's request validation now requires `bundle` on `/v1/deployments`.
903845df fixed the suites that nightly runs (it added `minimalBundle` to
e2e/coldid). `e2e/real` needs a real tailnet, so only release.yml runs it,
and it was missed.

## Fix

`e2e/real/mgmt` sends the same minimal bundle as e2e/coldid: an empty
module with no tailworks.jsonc.

## Tests

- `go vet -tags e2ereal ./e2e/real/...`: ok.
- `make e2e-real` (test tailnet 1, on the mini): passed, TestRealHostd,
  TestRealTailnet and TestMgmtRealMintJoinKill.
- `make lint test`: passed.
