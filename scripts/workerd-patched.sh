#!/bin/sh
# workerd-patched.sh: build the patched workerd that releases ship as
# bin/workerd-cluster (ADR-070): the workerd tag tailworks pins
# (package-lock.json), with the patches in docs/design/upstream/ applied
# in order, for this machine's OS and arch.
#
#   sh scripts/workerd-patched.sh                 build (and test) if not cached
#   sh scripts/workerd-patched.sh --no-test       skip workerd's cluster tests
#   sh scripts/workerd-patched.sh --print-path    print the cached binary's path
#                                                 (exit 1 if there is none)
#
# Output: dist/workerd-cluster/<os>-<arch>/{workerd-cluster,manifest.json}
# (TW_WORKERD_CLUSTER_DIR overrides dist/workerd-cluster). scripts/release.sh
# puts it into that target's tarball. manifest.json records the workerd
# version and tag, each patch's SHA-256, the bazel config and the binary's
# SHA-256; a build is reused only while the version and patches match.
#
# Needs git, bazelisk (or bazel) and workerd's build prerequisites
# (https://github.com/cloudflare/workerd#building-workerd: clang/LLVM, and
# Xcode or the Command Line Tools on macOS). The first build compiles V8
# and takes tens of minutes on a fast machine, more on a small one; bazel's
# cache (its output base, plus --disk_cache when TW_WORKERD_BAZEL_CACHE is
# set) makes later ones incremental.
#
# The workerd checkout is TW_WORKERD_SRC (default
# ~/.cache/tailworks/workerd-src): a clone of the public repository, only
# ever fetched from. Nothing here pushes anywhere.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

TEST=1
PRINT=0
for a in "$@"; do
	case $a in
	--no-test) TEST=0 ;;
	--print-path) PRINT=1 ;;
	*) echo "usage: workerd-patched.sh [--no-test] [--print-path]" >&2; exit 2 ;;
	esac
done

die() { echo "workerd-patched: $*" >&2; exit 1; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

# The patches, in the order they apply (the second builds on the first's
# ClusterConfig ordinal).
PATCHES="docs/design/upstream/workerd-degrade-on-lease-loss.patch docs/design/upstream/workerd-stable-node-id.patch"

VERSION=$(node -p 'require("./package-lock.json").packages["node_modules/workerd"].version')
TAG=v$VERSION
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in
arm64 | aarch64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) die "unsupported arch $(uname -m)" ;;
esac
# workerd's own release configs (its .bazelrc), as its release workflow uses.
case $os-$arch in
darwin-arm64) CONFIG=release_macos_arm64 ;;
darwin-amd64) CONFIG=release_macos_x64 ;;
linux-arm64) CONFIG=release_linux_arm64 ;;
linux-amd64) CONFIG=release_linux_x64 ;;
*) die "unsupported target $os-$arch" ;;
esac

OUTROOT=${TW_WORKERD_CLUSTER_DIR:-$ROOT/dist/workerd-cluster}
OUT=$OUTROOT/$os-$arch
BIN=$OUT/workerd-cluster
MANIFEST=$OUT/manifest.json

# What a cached build must match: the version and every patch.
want_patches=""
for p in $PATCHES; do
	[ -f "$p" ] || die "$p missing"
	want_patches="$want_patches $(basename "$p")=$(sha256 "$p")"
done
want_patches=${want_patches# }

cached() {
	[ -x "$BIN" ] && [ -f "$MANIFEST" ] || return 1
	node -e '
const m = require(process.argv[1]);
const [version, patches, sum] = process.argv.slice(2);
const got = m.patches.map((p) => p.name + "=" + p.sha256).join(" ");
process.exit(m.workerd === version && got === patches && m.sha256 === sum ? 0 : 1);
' "$MANIFEST" "$VERSION" "$want_patches" "$(sha256 "$BIN")"
}

if [ $PRINT = 1 ]; then
	cached || die "no build of workerd $VERSION with the current patches in $OUT (run scripts/workerd-patched.sh)"
	echo "$BIN"
	exit 0
fi
if cached; then
	echo "workerd-patched: $BIN is workerd $VERSION with the current patches (cached)"
	exit 0
fi

BAZEL=$(command -v bazelisk || command -v bazel || true)
[ -n "$BAZEL" ] || die "bazelisk (or bazel) not found: https://github.com/bazelbuild/bazelisk"

SRC=${TW_WORKERD_SRC:-$HOME/.cache/tailworks/workerd-src}
fresh=0
if [ ! -d "$SRC/.git" ]; then
	mkdir -p "$(dirname "$SRC")"
	git clone --filter=blob:none --no-checkout https://github.com/cloudflare/workerd "$SRC"
	fresh=1
fi
git -C "$SRC" fetch --quiet --filter=blob:none origin "refs/tags/$TAG:refs/tags/$TAG"
# A --no-checkout clone has an empty index, which git status reports as every
# file staged for deletion, so the local-changes check applies only to an
# existing checkout. checkout -f then drops that empty-index state; for an
# existing checkout, the check has already shown there is nothing to lose.
[ $fresh = 1 ] || [ -z "$(git -C "$SRC" status --porcelain --untracked-files=no)" ] || die "$SRC has local changes; commit or discard them (it is a build checkout)"
git -C "$SRC" am --abort >/dev/null 2>&1 || true
branch=tw-patched-$VERSION
git -C "$SRC" checkout --quiet -f -B "$branch" "$TAG"
for p in $PATCHES; do
	# A fixed identity and dates: the same tag and patches give the same commits.
	GIT_COMMITTER_NAME=tailworks GIT_COMMITTER_EMAIL=noreply@tailworks.invalid \
		git -C "$SRC" am --quiet --committer-date-is-author-date "$ROOT/$p" ||
		die "$p does not apply to workerd $TAG: rebase it (ADR-070, \"On a workerd pin bump\")"
done
echo "workerd-patched: $TAG + $(echo "$PATCHES" | wc -w | tr -d ' ') patches at $(git -C "$SRC" rev-parse --short HEAD) in $SRC"

cache=""
[ -z "${TW_WORKERD_BAZEL_CACHE:-}" ] || cache="--disk_cache=$TW_WORKERD_BAZEL_CACHE"
if [ $TEST = 1 ]; then
	# The tests the patches add, and the suites they touch (docs/design/upstream/README.md).
	(cd "$SRC" && "$BAZEL" test $cache \
		//src/workerd/server/cluster:cluster_test \
		//src/workerd/server/cluster/logic:cluster-logic_test \
		//src/workerd/server:workerd-cli_test \
		//src/workerd/server/server:workerd-server_test)
fi
(cd "$SRC" && "$BAZEL" build $cache --strip=always "--config=$CONFIG" //src/workerd/server:workerd)
built=bazel-bin/src/workerd/server/workerd # the build above's output
[ -f "$SRC/$built" ] || die "bazel built no binary ($SRC/$built)"

mkdir -p "$OUT"
rm -f "$BIN.tmp"
cp "$SRC/$built" "$BIN.tmp"
chmod 755 "$BIN.tmp"

# Verify before it replaces anything: it runs, it is the pinned version, it
# has both changes (internal/workerdcaps's probe), and it is for this target.
v=$("$BIN.tmp" --version) || die "the built workerd does not run"
want_date=$(echo "$VERSION" | sed -E 's/^1\.([0-9]{4})([0-9]{2})([0-9]{2})\..*/\1-\2-\3/')
case $v in *"$want_date"*) ;; *) die "the built workerd says \"$v\", want $want_date ($VERSION)" ;; esac
LC_ALL=C grep -q -a degradeOnLeaseLoss "$BIN.tmp" || die "the built workerd lacks degradeOnLeaseLoss"
LC_ALL=C grep -q -a WORKERD_CLUSTER_NODE_ID "$BIN.tmp" || die "the built workerd lacks WORKERD_CLUSTER_NODE_ID"
node scripts/check-arch.mjs "$os" "$arch" "$BIN.tmp"
if [ "$os" = darwin ]; then
	codesign --force --sign - "$BIN.tmp" # arm64 macOS runs only signed code (release.sh signs again)
fi
mv "$BIN.tmp" "$BIN"

node -e '
const fs = require("node:fs");
const [out, version, tag, commit, config, os, arch, sum, ...patches] = process.argv.slice(1);
fs.writeFileSync(out, JSON.stringify({
  workerd: version, tag, commit, config, os, arch, sha256: sum,
  patches: patches.map((p) => { const [name, sha256] = p.split("="); return { name, sha256 }; }),
  built: new Date().toISOString(),
}, null, 2) + "\n");
' "$MANIFEST" "$VERSION" "$TAG" "$(git -C "$SRC" rev-parse HEAD)" "$CONFIG" "$os" "$arch" "$(sha256 "$BIN")" $want_patches
echo "workerd-patched: $BIN ($(echo $v), $CONFIG, sha256 $(sha256 "$BIN"))"
