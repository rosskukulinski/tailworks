Last update: 2026-12-09 PT. `tw upgrade <version>` keeps a prerelease suffix (#711).

- `upgradeWantVersion` (cmd/tw/upgrade_fleet.go) now returns the parsed
  version plus its suffix, so `0.6.0-rc.1` stays `0.6.0-rc.1` for both
  `tw upgrade` and `tw upgrade fleet`. A leading `v` is still dropped.
- mgmt's `PlanUpgrade` still normalizes `To` with `Semver.String()`; its
  catalog lookup ignores the suffix, so the fleet path's behaviour is
  unchanged server-side.
- Test: `TestUpgradeWantVersionKeepsPrerelease` (cmd/tw/upgrade_want_test.go).
