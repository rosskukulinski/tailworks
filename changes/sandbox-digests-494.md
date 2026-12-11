---
kind: feature
upgrade: []
---
`cloudflare/sandbox` containers on arm64 hosts no longer need a manual
build and push. tailworks' arm64 rebuilds of sandbox 0.12.14, 1.0.0 and
1.0.1 are published to `ghcr.io/rosskukulinski/cloudflare-sandbox`, pinned by
digest in the default alias map, and mgmt fetches each one into its registry
on first use (verified against the digest, shared by every tenant).

Operator action: none, unless tw-mgmt runs with `-no-mirror`. Then build the
rebuilds with `guest/images/build-sandbox-images.sh` and push them with
`tw image push`, as before.
