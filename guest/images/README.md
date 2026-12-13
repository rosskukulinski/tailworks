# Container images for arm64 hosts (ADR-032 D3)

Cloudflare publishes `docker.io/cloudflare/sandbox` for **linux/amd64 only**.
On arm64 tailworks hosts, `hostd/image.DefaultAliases` swaps in tailworks' own arm64
rebuilds, so app code and Dockerfiles stay unchanged:

| ref the app names | arm64 host resolves to |
|---|---|
| `docker.io/cloudflare/sandbox:0.12.14` | `tw.local/cloudflare-sandbox:0.12.14-arm64` |
| `docker.io/cloudflare/sandbox:1.0.1` | `tw.local/cloudflare-sandbox:1.0.1-arm64` |

amd64 hosts use the stock images. The alias applies in two places:

- **at deploy** (mgmt, `internal/registry.Resolver`): the stock ref is pinned to
  the rebuild in tailworks' registry (`public/cloudflare-sandbox`) for arm64
  hosts, to the mirrored stock image for amd64 ones; hosts without a registry
  still alias in `image.Store.Resolve`. mgmt fills a missing rebuild from the
  alias's digest-pinned `source` (the published image, below); without one,
  or with `-no-mirror`, the operator pushes it with `tw image push`;
- **at build time** (`tw deploy`, `internal/imagebuild`): a Dockerfile
  `FROM docker.io/cloudflare/sandbox:<v>` (or `COPY --from=` it, or an ARG
  default naming it) is built for arm64 with a BuildKit named context
  (`--build-context docker.io/cloudflare/sandbox:<v>=oci-layout://…`, the
  rebuild fetched from tailworks' registry or the local Docker store), so the app's
  Dockerfile is used as written. (This script still uses `docker-image://`
  contexts on images it has just loaded.)

## How the rebuilds are produced

`guest/images/build-sandbox-images.sh OUT_DIR` (on the developer machine;
macOS + OrbStack or Linux + docker buildx). It clones
github.com/cloudflare/sandbox-sdk (Apache-2.0) into a fresh temp dir, checks
that each release tag points at the pinned commit, and builds only its own
Dockerfiles inside BuildKit (the clone is treated as data):

| image | source | build |
|---|---|---|
| `cloudflare-sandbox:0.12.14-arm64` | tag `@cloudflare/sandbox@0.12.14` = `b96de6e` | `packages/sandbox/Dockerfile`, target `default`, `SANDBOX_VERSION=0.12.14`, `BUN_VERSION` from `.bun-version` (1.4.4), `NODE_VERSION=22.23.4` (the tag's `docker-bake.hcl`), `--platform linux/arm64` |
| `cloudflare-sandbox:1.0.0-arm64` | tag `@cloudflare/sandbox@1.0.0` = `f9e972a` | `images/sandbox-tools/Dockerfile`, target `image` (the static `sandbox-shim`) |
| `cloudflare-sandbox:1.0.1-arm64` | tag `@cloudflare/sandbox@1.0.1` = `8a535b3` | same, at 1.0.1 |

**The one source change** (0.12.14 only): `packages/sandbox-container/build.ts`
hard-codes `bun build --compile --target=bun-linux-x64` (and `-x64-musl`) for
the control server binary `/container-server/sandbox`, so an arm64 build of
the Dockerfile still ships an x86-64 binary (`exec format error` in the
guest). The script rewrites the target to `bun-linux-arm64` before building.
The 1.0.x shim Dockerfile's `verify` stage asserts x86-64, so the script
builds the `image` target (which `verify` does not gate) directly; the shim
is a static Rust binary built natively for the platform.

Everything the upstream Dockerfiles download is pinned upstream
(cloudflared, fuse-overlayfs, python-build-standalone by sha256; their base
images by tag). The script also builds the e2e images
(`Dockerfile.debian-trixie-python`: the raw-exec flow's image, Debian trixie
+ python3 + the 1.0.1 shim, standing in for Cloudflare's non-public
`cloudflare/debian-trixie`; and the two upstream `examples/minimal`
Dockerfiles, unmodified, with the aliases as named contexts), `docker
save`s every image to `OUT_DIR`, and writes `OUT_DIR/images.json` (the
index `image.DirSource` reads) and `SHA256SUMS`.

`Dockerfile.debian-trixie-python`'s two `FROM` lines are pinned by digest
(`…:trixie@sha256:…`, `…:1.0.1@sha256:…`; issue #890), and Dependabot's
`docker` entry (`.github/dependabot.yml`) opens a PR when a tag moves. The
script reads the shim donor's ref from the Dockerfile for the arm64 named
context, so the pin lives in the Dockerfile only; it refuses a donor that
isn't `cloudflare/sandbox:1.0.1`, because a new donor version is a new shim
rebuild (the 1.0.1 pins above move with it). The table in
`docs/RELEASING.md` "Upstream advisories" owns these pins.

Built 2026-11-13 on macOS (OrbStack, BuildKit 0.33.1): the 0.12.14 rebuild is
~250 MB as a tarball and 569 MiB as erofs; the shims are 1.6 MB.

## Publishing

`.github/workflows/publish-sandbox-images.yml` (run by hand by a maintainer)
builds the three rebuilds with this script on a hosted `ubuntu-24.04-arm`
runner and pushes them as `ghcr.io/rosskukulinski/cloudflare-sandbox:<v>-arm64`
(immutable tags: an existing tag is never overwritten; `--provenance=false`;
the licence and a link to this file as OCI labels). The digests it reports go
into `sandboxSourceDigests` in `internal/registry/aliassource.go` in a normal
PR, which makes them the default aliases' `source`; `make test-images` checks
each one resolves. Until then those digests are placeholders and the aliases
have no `source`.

Each image a run pushes also gets a build provenance attestation (issue
#888): a signed statement, stored by GitHub, that this workflow built that
digest. Check one with
`gh attestation verify oci://ghcr.io/rosskukulinski/cloudflare-sandbox:1.0.1-arm64 -R rosskukulinski/tailworks`.
A tag that already existed is not re-attested by a later run (it didn't
build it), so an image published before the attestation step has none.

## Licence

The sandbox-sdk sources are Apache-2.0 (© Cloudflare, Inc.); the rebuilds are
redistributed under the same licence, with this file as the notice of the
change above.
