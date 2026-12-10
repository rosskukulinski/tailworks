# flaky-credwait-725

Last update: 2026-12-09 21:32 PT. Gave TestMM_H05 room under -race on a loaded runner (#725).

## What changed

`mgmt/credwait_test.go`: `TestMM_H05_CredentialWaitSeesOtherReplicasMint`
now long-polls with a 20 s wait (was 10 s) and asserts the credential was
released before `wait/2` (10 s) instead of within a fixed 2 s. The bound
is still the behaviour under test: a replica that misses another replica's
mint waits the whole 20 s (and returns `identity_pending`). The poll runs on
real timers (`time.After(credentialPoll)`), so the test can't use synctest
or the store clock without changing `Credential`. The flake took 3.6 s.

## Tests

- `go test -race -run TestMM_H05 -count=10 -v ./mgmt/` with 18 `yes` CPU
  burners running: PASS 10/10, released after 509 to 514 ms each.
- `make lint`: PASS (local, after merging `origin/master`).
- `make test` (offloaded to mbp with `mbp-test.sh`): PASS.
