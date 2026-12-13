# revert-sandbox-donor-103

Dependabot's docker PR #1028 moved the `cloudflare/sandbox` shim donor in
`guest/images/Dockerfile.debian-trixie-python` from 1.0.1 to 1.0.3. That is a
version move, not a digest move, so `build-sandbox-images.sh` refuses it.
The release rehearsal's `mac-firecracker` job (run 49074233756) failed with:
"no 'FROM docker.io/cloudflare/sandbox:1.0.1… AS sandbox-tools' line to alias".

- Restored the 1.0.1 pin (its digest is the same as before #1028).
- `.github/dependabot.yml`: ignore version updates of `cloudflare/sandbox`;
  digest moves of the 1.0.1 tag still come through. Adopting a newer donor
  is a manual change (`docs/RELEASING.md`).

## Tests

- `make lint`: see PR body.
- `gh workflow run release.yml -f tag=revert-sandbox-donor-103 -f rehearsal=true -f only=mac-firecracker`.
