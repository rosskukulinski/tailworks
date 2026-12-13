Last update: 2026-12-12 PT. Audit 2026-12 supply-chain fixes: #885, #888, #889, #890 (security-dataplane SD-03, SD-06, SD-07, SD-08).

# fix-supply-chain-scripts

## What changed

- **#885 `install.sh` without `ssh-keygen`** (`scripts/install.sh`): a
  signed release is refused with `needs ssh-keygen (OpenSSH) … or pass
  --allow-unsigned`, as `get.sh` does, instead of a warning and an install
  on same-origin checksums. The header comment, `docs/INSTALL.md` "Verify a
  release" and `docs/RELEASING.md` "Signing" say so. `tw upgrade`
  (`cmd/tw/upgrade.go`) and hostd's self-upgrade (`hostd/upgrade.go`) run
  `install.sh` after verifying the signature in Go; on a machine without
  `ssh-keygen` they now pass `--allow-unsigned` themselves
  (`releasesig.HaveSSHKeygen`, `internal/releasesig/sshkeygen.go`), so
  their behaviour is unchanged (before: install.sh warned and went on).
  The alternative, making `ssh-keygen` a hard requirement of self-upgrade
  too, is a product call the issue didn't make; it is noted in the PR.
- **#888 build provenance** (`.github/workflows/release.yml`): the `build`
  job attests `dist/tailworks-*.tar.gz` and `dist/SHA256SUMS` with
  `actions/attest-build-provenance@4d101475… # v4.2.2`; it is the only job
  with `id-token: write` and `attestations: write`. The `release` job runs
  `gh attestation verify … --signer-workflow …/release.yml` on every file
  after the upload (the issue's "release-check.sh asserts the attestation"
  can't be: release-check.sh runs in `gates`, before the build).
  `publish-sandbox-images.yml` attests the digest of each image a run
  pushes (`subject-checksums`; an already-published tag is not
  re-attested), with the same two permissions on its one job; the
  attestation stays in GitHub, not the registry, so the image remains a
  plain manifest for mgmt's mirror. `runs-on` untouched everywhere. Docs:
  INSTALL.md "Verify a release", RELEASING.md "Signing" and "Review the
  draft", guest/images/README.md "Publishing".
- **#889 `scripts/check-secrets.sh`**: a `secret <what> <regex> [allowed]`
  helper flags private-key PEM headers, GitHub tokens (`gh[opsur]_…`,
  `github_pat_…`), AWS access key IDs (`AKIA…`, minus AWS's documented
  `…EXAMPLE` IDs, which `hostd/r2/r2_test.go`'s SigV4 vector uses), npm
  and Slack tokens, next to the Tailscale key shape; it prints file:line
  only, never the match. The home-directory and "push(ed) only to private"
  checks are unchanged. Fixtures: `scripts/testdata/check-secrets/` (one
  obviously fake value per shape, plus `home-dir.md`, `private-notes.md`
  and `clean.md` with the documented placeholders), excluded from the check
  on this repo. `scripts/check-secrets-test.sh` (`make check-secrets-test`)
  runs the check on each fixture in a throwaway git repo; `make lint` runs
  it before `check-secrets.sh`. `scripts/pre-commit` (the hook
  `install-hooks.sh` copies into `.git/hooks`) refuses the same shapes on
  the staged diff and excludes the fixture directory; the self-test runs
  it on each staged fixture too. The Tailscale-key fixture is the one the
  self-test assembles at run time instead of a tracked file: the hook
  refuses to commit that shape wherever it is (the installed hook refused
  the first attempt at this commit over it), which is the hook's job, so
  no tracked file carries it. The installed copy is updated only by
  re-running `sh scripts/install-hooks.sh`.
- **#890 Dependabot and the guest Dockerfile**: `.github/dependabot.yml`
  gets a `docker` entry for `/guest/images`; both `FROM` lines of
  `guest/images/Dockerfile.debian-trixie-python` are pinned by digest
  (`debian:trixie@sha256:3cda3ca4…`, the index; `cloudflare/sandbox:1.0.1@sha256:e796e813…`).
  `build-sandbox-images.sh` reads the donor ref from the Dockerfile for the
  arm64 named context (and fails without it), so the pin lives in one
  place and a Dependabot digest bump can't desynchronise the alias. The
  row is in RELEASING.md "Upstream advisories"; the manual-pin list names
  the sandbox-sdk tags/commits. guest/images/README.md updated.
- `security/LEDGER.md`: the four rows marked fixed in place, with the test
  or check that pins each. `changes/fix-supply-chain-scripts.md` (kind fix).

## Commands run

- `make install-test`: `install_test: ok` (new cases: without ssh-keygen a
  signed release is refused with the hint and installs nothing;
  `--allow-unsigned` installs with a warning; an unsigned local build still
  installs).
- `go test -count=1 -run TestSelfUpgrade ./hostd/`: ok
  (`TestSelfUpgradeInstallSSHKeygen`: with ssh-keygen on PATH install.sh
  gets no `--allow-unsigned`; with a PATH of only `sh` it does).
- `sh scripts/check-secrets-test.sh`: `check-secrets-test: ok (11 fixtures)`.
- `sh scripts/check-secrets.sh` with everything staged: `check-secrets: ok`
  (the fixtures are excluded; nothing else in the tree matches the new
  shapes).
- Dockerfile pin check (arm64, OrbStack): `docker buildx build --platform
  linux/arm64 --provenance=false -f guest/images/Dockerfile.debian-trixie-python
  --build-context "<donor from the Dockerfile>=docker-image://tw.local/cloudflare-sandbox:1.0.1-arm64"`
  builds; BuildKit matched the digest-qualified named context
  (`[context cloudflare/sandbox:1.0.1@sha256:e796…] tw.local/cloudflare-sandbox:1.0.1-arm64`),
  the image runs `python3 --version` (3.13.5) with `/usr/local/bin/sandbox-shim`
  on aarch64, and its config digest (`e7130f8e…`) is the one
  `status/fix-forkbomb-exec-hang.md` cites for the same image.
- YAML: `.github/workflows/release.yml`, `publish-sandbox-images.yml` and
  `.github/dependabot.yml` parse (Ruby Psych; actionlint isn't installed).
- `go run ./internal/catalog/changes validate changes/fix-supply-chain-scripts.md`: valid.
- `make lint` (once, after everything else): passed; its tail is
  `check-secrets-test: ok (11 fixtures)` then `check-secrets: ok`
  (api-check, compat-check, changes-check, gofmt, go vet with every
  build tag, staticcheck, vulncheck all green). The pre-commit hook, the
  self-test's hook cases and the run-time Tailscale-key fixture came after
  that run, so those scripts were re-run on their own:
  `sh scripts/check-secrets-test.sh` → `check-secrets-test: ok (11
  fixtures)`; the installed hook and `sh scripts/pre-commit` on this
  branch's staged diff → exit 0; `sh scripts/check-secrets.sh` →
  `check-secrets: ok`. Nothing lint vets (Go, API, docs tables) changed.

## Not run

- A release rehearsal (`gh workflow run release.yml -f tag=master -f rehearsal=true`)
  and `publish-sandbox-images.yml`: maintainer-run workflows; the first
  rehearsal after merge shows the attestations on the run summary.
- `make test-images` (Docker, network to ghcr.io): it doesn't build this
  Dockerfile; the direct build above covers the change.
- `make e2e-tw-upgrade` / the full `make test`: left to CI by the lead's
  instruction (eight branches and two suites on this machine).

## Gaps

- Releases up to v0.8.0 have no attestation; the next one is the first.
- The repository settings the issue #889 also asks for (GitHub secret
  scanning, push protection, Dependabot security updates) are the
  maintainer's, not in this repo.
