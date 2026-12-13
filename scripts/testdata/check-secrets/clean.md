# check-secrets fixture: the documented placeholders, which must pass

- Home directories with placeholder users: `/Users/me/.tailworks`,
  `/home/user/.tailworks`, `/Users/runner/work`, `~/.tailworks`.
- The AWS documentation's example key ID in a SigV4 test vector:
  `AKIAIOSFODNN7EXAMPLE`.
- An elided Tailscale key in an example: `tskey-auth-kXXXXXXXXXXX-…`.
- A token placeholder: `ghp_<token>`, `npm_<token>`.
- Prose that names a private key without a PEM header: the release
  signing key is an Ed25519 private key kept outside the repository.
