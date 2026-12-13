---
kind: fix
upgrade: []
---
Release supply chain, from the December 2026 audit (#885, #888, #889, #890).

- **`install.sh` refuses a signed release it can't check.** Without
  `ssh-keygen` (OpenSSH) it used to warn and install; now it stops with the
  same message as `get.sh`, and `--allow-unsigned` installs anyway. `tw
  upgrade` and a host's self-upgrade verify the signature in Go before they
  run `install.sh`, so on a machine without `ssh-keygen` they pass it
  `--allow-unsigned` themselves and keep working.
- **Build provenance.** Every release tarball and the release's
  `SHA256SUMS` carry a GitHub build provenance attestation next to the SSH
  signature: `gh attestation verify SHA256SUMS -R rosskukulinski/tailworks`
  (INSTALL.md, "Verify a release"). The arm64 sandbox rebuilds published to
  ghcr.io get one too.
- The e2e container image's base images are pinned by digest and watched by
  Dependabot; `scripts/check-secrets.sh` also flags private keys and GitHub,
  AWS, npm and Slack tokens.

Operator action: a machine that installs release tarballs by hand with
`install.sh` needs OpenSSH's `ssh-keygen` (it already did for `get.sh`), or
`--allow-unsigned`.
