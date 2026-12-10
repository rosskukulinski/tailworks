# flaky-cliflow-kill-723

Last update: 2026-12-09 21:32 PT. TestCLIEndToEnd (e) reports kill latency instead of asserting 1 s (#723).

## What changed

`e2e/cliflow/cliflow.go` check (e): the `tw kill --cascade` CLI round
trip now fails only past `e.tmo(10 s)` (was 1 s), a failure-only bound that
catches a hung kill. The maintainer chose "report only" on #723:
`kill_cli_ms`, `kill_api_ms` and `kill_push_ms` stay in the results as
numbers, and a sub-second kill is checked by a benchmark or e2e suite on an
idle machine, not by `make test`. The flake had the push to hostd alone at
1.44 s on a loaded runner.

Unchanged: the 1 s bounds on a new request to a killed object answering 410
in the same check. They didn't flake in #723.

## Tests

- `go test -run TestCLIEndToEnd -count=5 -v ./cmd/tw/` (after `make deps`)
  with 18 `yes` CPU burners running: PASS 5/5, kill CLI 173 to 213 ms.
- `make lint`: PASS (local, after merging `origin/master`).
- `make test` (offloaded to mbp with `mbp-test.sh`): PASS.
