Last update: 2026-12-12 17:55 PT. Fix for the December 2026 audit's withheld Critical (H-release-artifact-path): release-artifact path parameters validated and the open confined to the release directory. Gates below.

## What

`GET`/`PUT /v1/releases/{version}/artifacts/{name}` passed both path
parameters to the filesystem unvalidated. The spec's patterns are not
enforced at runtime (the generated server binds the unescaped `PathValue`
and calls the handler; no request validator is installed), and a
percent-encoded separator inside one segment survives `http.ServeMux`'s
cleaning. The GET route's role is `admin|host`, so a registered host could
read any file tw-mgmt's user can read; an admin could write anywhere it
can.

Measured before the fix, on the real router (`TestReleaseArtifactPathConfined`
against the unfixed handlers): three host GETs returned a canary two levels
above the release directory (200); three admin PUTs wrote there (201):
`<base>/SHA256SUMS`, `<base>/escaped/SHA256SUMS`, `<base>/evil`.

## Change

- `mgmt/release_paths.go` (new): the two patterns, byte for byte the
  spec's (and hostd's `artifactNameRE`); `checkReleaseArtifact` (400
  `bad_request`); `releaseArtifactOK`, which also writes an audit `deny`
  with code `release_artifact_path` and the caller; `clipParam`;
  `createTempIn` (an `O_EXCL` dot-file inside an `os.Root`).
- `mgmt/upgrades.go`: `releaseDir` returns "" for a malformed version, so
  `artifactNames`, `artifactSum` and the upgrade planner are confined too;
  `artifactSum` no longer reads `./SHA256SUMS` relative to the CWD when
  there is no release directory (pre-existing).
- `mgmt/v1_upgrades.go`: both handlers validate first, then open through
  `os.OpenRoot(dir)`; the upload's temp file and rename go through the root.
- `mgmt/api_test.go`: `testEnv.expectSpecErr` lets a test send requests
  that break the spec on purpose (the suite's validator otherwise fails the
  test); responses are still checked. `specReporter` is unchanged for the
  other call sites.
- `mgmt/release_paths_test.go` (new): `TestReleaseArtifactPathConfined`
  (ten version/name pairs, as host and as admin, 400 + audited, nothing
  read or written outside, well-formed flow works),
  `TestReleaseArtifactPatterns` (table + each pattern string is in
  `api/openapi.yaml`).
- `changes/fix-release-artifact-path.md` (`kind: security`), LEDGER row
  `H-release-artifact-path` **fixed** + run-log line, RED-TEAM note
  2026-12-12.

## Sweep (other request-controlled filesystem paths in mgmt, internal/mgmtd)

Every `filepath.Join` / `os.Open*` / `os.ReadFile` / `os.WriteFile` /
`os.Remove` in `mgmt/*.go` and `internal/mgmtd/*.go` (non-test) was read:

| Site | Component from a request? | Verdict |
| --- | --- | --- |
| `mgmt/v1_upgrades.go` artifact GET/PUT | yes (path params) | fixed here |
| `mgmt/upgrades.go` `releaseDir`/`artifactNames`/`artifactSum` | version from the catalog (`ImportReleases` normalises it with `version.Parse` → `X.Y.Z`) and from plans (`run.To`, a catalog version) | now also guarded by `releaseDir`'s pattern check |
| `mgmt/custody.go` `path(name)` | name is hashed (`hex(sha256(name)[:16])`) | safe by construction |
| `mgmt/registry.go` blobs | fixed dir; blob names from digests (checked elsewhere, ADR-032) | not request paths |
| `mgmt/replicas.go`, `mgmt/server.go` token/sock, `mgmt/service.go`, `mgmt/sharedsecret.go`, `mgmt/storecopy.go`, `mgmt/custodymigrate.go` | config paths only | n/a |
| `internal/mgmtd/mgmtd.go`, `joinkey.go` | config/state paths only | n/a |

No other site joins a request value onto a path.

## Gates (2026-12-12, this worktree, off master 85ea87aa)

| Command | Result |
| --- | --- |
| `go test -count=1 -run 'TestReleaseArtifactPathConfined\|TestReleaseArtifactPatterns\|TestReleaseArtifacts$' ./mgmt/` | before the fix: `TestReleaseArtifactPathConfined` FAIL (3 host GETs 200 with the canary, 3 admin PUTs 201 outside the directory, `releaseDir("..")` = base, 0 deny records); after: ok |
| `make lint` | exit 0 (`check-secrets: ok`) |
| `make test` | 72 packages ok, 1 FAIL: `hostd` `TestFenceClosesOpenWebSockets` ("the open WebSocket to the fenced copy was not closed within 10 s of the revoke"), the known load flake (#653, #799; `make lint` was running at the same time). Alone: `go test -race -count=1 -run TestFenceClosesOpenWebSockets ./hostd/` ok (3 s); the whole package again without other load: `go test -race -count=1 -timeout 20m ./hostd/` ok (319 s). Nothing in `hostd` is touched by this branch. |
| `make e2e-upgrade` | `TestUpgradePreviousToCandidate` PASS (41 s; previous release "self" stamped 0.0.1, the newest published release being this tree's version); the host downloads its tarball through the fixed route |
| `make e2e-tw-upgrade` | ok (149 s): `TestJoinedHostFleetUpgrade` PASS (33 s; a joined host installs the release pushed from mgmt, downloaded through the fixed route), `TestTwUpgradeSingleMachine` PASS (113 s), `TestUpDownBudget` PASS |

## Not done / for the lead

- The spec is unchanged (its patterns were right). Every other `/v1`
  parameter `pattern` is still unenforced at runtime; a request validator
  at the router (the suite's `mgmt/api/v1/validate.go` already runs one)
  is the structural fix. Not filed from this branch.
- `tw upgrade import <tarball>` of a release whose `VERSION` carries a
  suffix (`0.6.0-rc.1`) is now refused at mgmt with 400. It never worked
  end to end: hostd refused such a name at push time
  (`hostd/upgrade.go` `artifactNameRE`), and the catalog normalises the
  version to `X.Y.Z`. No published release has a suffix.
- Private advisory and patch release: the lead's call (SECURITY.md).
