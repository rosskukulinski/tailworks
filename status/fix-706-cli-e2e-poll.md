Last update: 2026-12-09 17:30 PT. Fixed the flaky TestCLIEndToEnd agent-object call (#706).

## What and why

`cmd/tw` `TestCLIEndToEnd` failed at `redeployAfterUndeploy`'s agent-object
call (`e2e/cliflow/redeploy.go`) with `Client.Timeout exceeded`. It wasn't a
slow cold start. The CI logs for both failures (run 48355592894, "after the
deploy again", and run 48355496426, "before undeploy") show the test calling
the IP of the old, killed agent node (100.64.0.13 and 100.64.0.3) while hostd
had the new node ready at another IP (100.64.0.18 and 100.64.0.12) seconds
later.

Cause: the hermetic tests' testcontrol never deletes nodes (the fake
Tailscale API only records `DELETE /device`), and it names a node
`<hostname>.<domain>`. So after `tw down --purge` or `tw undeploy`, the
re-created workload node shares its MagicDNS name with every dead
predecessor in the client's netmap. `peerIP` returns the first match in the
peer map's iteration order, which for small maps keeps picking the same
entry. The old retry loop called `peerIP` again on each try, so it kept
hitting the dead node until the 90 s deadline.

This is not a product delay. On a real tailnet, deleting the device removes
it from the netmap. The new node was ready about 5 s after the kill in both
failing runs.

Fix: `callAgent` now tries every address the name has (`PeerIPs`) on each
round and polls until a 3-minute deadline (scaled by `Slow`). Any answer
other than 200 still fails the test at once. It logs which addresses went
unanswered. The other first calls in `Run` go to names that are new in a
fresh testcontrol, so they can't hit a stale entry. They keep their single
45 s call because `agent_first_request_ms` measures that call.

## Tests

- `go test ./cmd/tw -run 'TestCLIEndToEnd$' -count=1 -v`: PASS. The log shows
  "after the deploy again: agent object answered at 100.64.0.18 after 1
  unanswered requests to [100.64.0.13]", which is the stale entry reproduced
  locally.
- `go test ./cmd/tw -run 'TestCLIEndToEnd$' -count=5 -v`, run alongside
  `go test -count=1 ./mgmt/... ./hostd/... ./netd/...` (load average 14):
  5/5 PASS. Every run hit one or two dead entries and recovered.
- `make lint`: ok. `make changes-check`: ok (nothing upgrade-relevant).
- `make test` (on mbp via `mbp-test.sh`): PASS, with no failures.
