# flaky-675-mm-f9

Fixes #675: `mgmt` `TestMM_F9_AssignmentFence` flaked with `no_host: no eligible host (h1: not live)`.

**Cause:** the test built its own store (not `testEnv`, so no `keepStoreHostsLive`) on the real
clock. h1 registers once and never heartbeats, so it is live only for `HostLeaseTTL` (10 s). On a
loaded runner the three deploys could take longer than that.

**Fix:** freeze the store clock with `st.SetClock(&stepClock{...})`, as `TestMM_F4_GuardedTakeover`
does. Liveness isn't what this test checks; the assertions about fences are unchanged.

## Tests
- `go test ./mgmt -run TestMM_F9_AssignmentFence -count=200 -cpu 1` with one `yes` hog per CPU: ok
- same, without `-cpu 1`, under the same load: ok
- `make lint`: ok
- `make test` (on mbp via mbp-test.sh): ok
- `make e2e-multimgmt`: not relevant, the change is to one in-process unit test
