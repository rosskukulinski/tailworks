# join-self-upgrade-751: joined hosts take fleet upgrade runs (#751)

Issue #751, option 1 (the maintainer's choice).

## What changed

- `cmd/tw/up_join_upgrade.go` (new): on a host joined with `tw up --join`,
  the supervisor passes `-self-upgrade` to tw-hostd when tw-hostd runs from
  an install.sh prefix, and on its exit status 75 re-executes itself
  (`syscall.Exec`, same pid) from `<prefix>/bin/tw`, which starts the new
  tw-hostd. Not while stopping (a `tw down` that races the restart wins).
  If the exec fails, the supervisor restarts tw-hostd as usual.
- npm install (and a dev build): no `-self-upgrade` (tw-hostd would refuse
  to start). The host registers without the `self-upgrade` feature, so an
  upgrade run shows it as an operator step and waits for it to re-register
  at the target (existing mgmt behaviour; the operator-step text now names
  the npm path).
- `cmd/tw/up.go`: 9 lines: a `child.onExit` hook, the hostd arg, the hook's
  wiring.
- `tw status` on a joined host: an `upgrades` line and `selfUpgrade` in
  `--json` (schema/cli.schema.json). `tw doctor`'s transport row says the same.
- Bug found by the new e2e: `mgmt.pushJSON` decoded the host's 202 into
  `nil` (`json: Unmarshal(nil)`), so every upgrade push to a
  self-upgrading host counted as failed and was repeated every few seconds
  (the host reinstalled each time) until the run paused after `--settle`.
  A nil answer value now means "a 2xx is success". Unit test
  `TestPushJSONNoAnswer`.
- Docs: docs/hosts.md, docs/upgrading.md (fleet section and npm section).
- e2e: `TestJoinedHostFleetUpgrade` (e2e/twupgrade/join_test.go): mgmt
  machine at T (VERSION's next patch), a joined install.sh prefix at
  VERSION; `tw upgrade import` + `tw upgrade fleet T` upgrade the joined
  host; its VERSION is T, the supervisor pid is unchanged, the supervisor
  log shows the re-exec, mgmt sees h2 at T, and `tw down`/`tw up` keeps it.
  Binaries are built with `go build -overlay` replacing
  internal/releasesig/allowed_signers with the run's key (the host agent
  trusts only built-in keys). `release.Catalog` added to release_test.go
  (tw upgrade import needs share/tailworks/catalog.json).

## Tests run

- `make lint`: ok
- `make test`: ok (local; mbp unreachable)
- `make e2e-placement`: ok (TestUpJoinHermetic included)
- `make e2e-tw-upgrade`: ok (new TestJoinedHostFleetUpgrade 52s, TestTwUpgradeSingleMachine, TestUpDownBudget)
- `make e2e-upgrade`: ok
- `make cli-docs`: no change; `make changes-check`: ok (fragment with cli-json)

Skipped: `make e2e-multimgmt` (needs Docker; the change in mgmt is the
push's answer decoding, run by whichever replica holds the run's lease).
