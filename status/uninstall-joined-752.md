# uninstall-joined-752

Issue #752: `tw uninstall` on a `tw up --join` host.

## Done

- `tw uninstall` on a joined host (tw.json mode "joined") no longer waits
  for a local mgmt or needs `--force`. It stops the supervisor, removes the
  login service, the state dir and the install prefix as usual; no purge,
  no host deregistration, no node deletion with a credential.
- Taking the host out of the fleet is left as a named manual step:
  `tw host drain <id> && tw host rm <id>` where mgmt runs.
- The confirmation names the host and doesn't suggest `tw backup` (a joined
  host has no mgmt.db).
- Logic in `cmd/tw/uninstall_joined.go`; `uninstall.go` gets four small
  branches. Tests: `cmd/tw/uninstall_joined_test.go`.

## Tests

- `go test ./cmd/tw -run 'TestUninstall|TestUpJoin'`: ok
- `make lint`: ok
- `make test`: one failure, `hostd` `TestContainerPolyfill/MonitorAndRestart`
  (timing, unrelated); passed on rerun. `make test-js`: ok.
- `make e2e-placement`: not run (TestUpJoinHermetic not extended).
