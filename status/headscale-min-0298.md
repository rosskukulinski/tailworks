# headscale-min-0298

Follow-up to #738 / #1177: the Headscale profile's minimum is now v0.29.8.

## What changed

- `internal/headscale`: `MinVersion = "v0.29.8"`. `CheckVersion` (moved to
  `version.go`) still probes `POST /api/v1/policy/check` (absent before
  v0.29), then reads `GET /version` (`{"version":"v0.29.9",…}`, served
  unauthenticated on the API listener; checked on real v0.29.7 and v0.29.9)
  and compares with `golang.org/x/mod/semver` (now a direct dependency).
  `v`-less strings are accepted; a pre-release of a version is older than it
  (v0.29.8-beta.1 refused, v0.30.0-beta.1 accepted); a git-describe build
  (`v0.29.8-5-gabc`) compares as its base tag. A version that isn't semver
  (`dev`, empty, /version 404) is accepted: the server has grants, and only
  the #738 refusal depends on the patch level.
- `ErrTooOld` is wrapped with the reason; the v0.29.7 error says clients of
  different minor versions lose traffic and to use v0.29.8 or later. The
  `tw` fix text names both reasons. docs/errors.md `profile_unsupported`
  updated.
- e2e: `TestRefusesOldHeadscale` runs v0.28.0 and v0.29.7
  (`MixedMinorImage`).
- Docs: headscale.md ("Why the minimum is v0.29.8"), INSTALL.md, faq.md,
  RFC §7.2, ADR-015 (dated amendment), ADR-041 note, RELEASING.md, comments
  in go.mod, scripts/demo-headscale.sh, internal/policy/headscale.go,
  Makefile.
- The negative recipe `HEADSCALE_IMAGE=headscale/headscale:v0.29.7 make
  e2e-mixed-client` is kept: `TestMixedClient` runs no `tw`, so the version
  check doesn't stop it (verified: it still fails on v0.29.7 for the 1.104.7
  client).
- `changes/headscale-min-0298.md` (kind: breaking); the "v0.29.7 still
  works" sentence in `changes/headscale-recheck-738.md` replaced.

## Tests

- `go test ./internal/headscale/...`: ok
- `make lint`: ok
- `make test` (mbp offload): ok
- `make e2e-headscale` (Docker, local): PASS, incl.
  `TestRefusesOldHeadscale/{v0.28.0,v0.29.7}`
- `make e2e-mixed-client` (v0.29.9): PASS
- `HEADSCALE_IMAGE=headscale/headscale:v0.29.7 make e2e-mixed-client`:
  FAILs on stock-client-v1.104.7 as expected (recipe still valid)
