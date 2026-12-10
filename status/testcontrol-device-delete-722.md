Last update: 2026-12-09 21:45 PT. Hermetic device delete removes the node from MagicDNS (#722).

## What changed

- `netd/nettest/delete.go`: `Control.DeleteNode(stableID)`. testcontrol has
  no way to remove a node, so a deleted node is renamed out of MagicDNS
  (`deleted-<id>.ttest.ts.net`) and the hostname follower in `StartControl`
  no longer names it back, unless it makes a map request after the delete
  (as a node that registers again would). A re-created node is then the
  only peer with its MagicDNS name.
- `cmd/tw/cli_test.go`: `fakeTS` calls `DeleteNode` on `DELETE
  /api/v2/device/{id}` when its `ctl` field is set. Every single-tailnet
  `newFakeTS` caller sets it; the two-tailnet test doesn't (two testcontrols
  number nodes alike, so a stable ID is ambiguous there).
- `e2e/cliflow/redeploy.go`: `callAgent` resolves one address again
  (`peerIP` each round), keeping the 3-minute deadline. `PeerIPs` stays:
  `e2e/linux` uses it.

## Tests

- `go test ./netd/nettest -run TestDeleteNodeFreesName`: pass (2 s). With
  the rename removed, it fails: the name resolves to `[100.64.0.3 100.64.0.2]`.
- `go test ./cmd/tw -run 'TestCLIEndToEnd$' -count=5` at load average 48:
  5/5 pass, no "unanswered requests" lines. An instrumented run showed 14
  device deletes, all found in testcontrol.
- `make lint`: pass. `make changes-check`: ok (no release note needed).
- `make test` (offloaded to mbp): every package passes except `mgmt`, where `TestMM_H05_CredentialWaitSeesOtherReplicasMint` missed its 2 s wall-clock bound (a timing flake, not related to this change). Run again alone: pass.
- `make e2e-headscale`: not run; it uses Headscale, not testcontrol or
  this fake API.
