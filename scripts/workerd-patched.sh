#!/bin/sh
# workerd-patched.sh: fetch the patched workerd that releases ship as
# bin/workerd-cluster (ADR-patched-workerd). It is built and published by
# the fork https://github.com/rosskukulinski/tailworks-workerd (branch
# patched/v<version>: workerd's tag plus the patches; release
# v<version>-tw.<n>). scripts/workerd-cluster.json pins one release.
#
#   sh scripts/workerd-patched.sh [<os>-<arch>...]   fetch and verify the pinned
#                                                    build (default: this machine)
#   sh scripts/workerd-patched.sh --print-path       fetch this machine's build if
#                                                    needed and print its path
#   sh scripts/workerd-patched.sh --pin <release>    pin a fork release (writes
#                                                    scripts/workerd-cluster.json)
#
# Output: dist/workerd-cluster/<os>-<arch>/{workerd-cluster,manifest.json,
# patches/} (TW_WORKERD_CLUSTER_DIR overrides dist/workerd-cluster), which
# scripts/release.sh puts into that target's tarball.
#
# The pin holds the SHA-256 of the release's SHA256SUMS, and every file used
# is checked against SHA256SUMS, so a release can't change under a pin. The
# pin must name the workerd version in package-lock.json; on a pin bump,
# rebase the patches in the fork and pin its new release (docs/RELEASING.md).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
PIN=scripts/workerd-cluster.json

die() { echo "workerd-patched: $*" >&2; exit 1; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
# TW_WORKERD_CLUSTER_URL replaces https://github.com/<repo>/releases/download
# (a test can point it at a directory: file:///...).
fetch() { curl -fsSL --retry 3 -o "$2.tmp" "${TW_WORKERD_CLUSTER_URL:-https://github.com/$REPO/releases/download}/$RELEASE/$1" && mv "$2.tmp" "$2" || { rm -f "$2.tmp"; die "cannot download $1 from $REPO release $RELEASE"; }; }
# sumof <file>: the SHA-256 that SHA256SUMS lists for a release file.
sumof() { awk -v f="$1" '$2 == f || $2 == "*" f { print $1 }' "$SUMS"; }

VERSION=$(node -p 'require("./package-lock.json").packages["node_modules/workerd"].version')
OUTROOT=${TW_WORKERD_CLUSTER_DIR:-$ROOT/dist/workerd-cluster}
here() {
	os=$(uname -s | tr '[:upper:]' '[:lower:]')
	case $(uname -m) in
	arm64 | aarch64) echo "$os-arm64" ;;
	x86_64 | amd64) echo "$os-amd64" ;;
	*) die "unsupported arch $(uname -m)" ;;
	esac
}

if [ "${1:-}" = --pin ]; then
	[ $# = 2 ] || die "usage: workerd-patched.sh --pin <release>"
	REPO=$(node -p "require('./$PIN').repo")
	RELEASE=$2
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	SUMS=$tmp/SHA256SUMS
	fetch SHA256SUMS "$SUMS"
	fetch manifest.json "$tmp/manifest.json"
	[ "$(sha256 "$tmp/manifest.json")" = "$(sumof manifest.json)" ] || die "$RELEASE: manifest.json does not match SHA256SUMS"
	node -e '
const fs = require("node:fs");
const [pin, manifest, release, sums, version] = process.argv.slice(1);
const m = JSON.parse(fs.readFileSync(manifest, "utf8"));
if (m.release !== release) throw new Error(`the manifest is for ${m.release}, not ${release}`);
if (m.workerd !== version) throw new Error(`${release} is workerd ${m.workerd}; package-lock.json pins ${version}`);
const p = JSON.parse(fs.readFileSync(pin, "utf8"));
const out = { repo: p.repo, release, workerd: m.workerd, commit: m.commit, sha256sums: sums, targets: Object.keys(m.targets).sort() };
fs.writeFileSync(pin, JSON.stringify(out, null, 2) + "\n");
' "$PIN" "$tmp/manifest.json" "$RELEASE" "$(sha256 "$SUMS")" "$VERSION"
	echo "workerd-patched: pinned $RELEASE in $PIN"
	exit 0
fi

PRINT=0
TARGETS=""
for a in "$@"; do
	case $a in
	--print-path) PRINT=1 ;;
	-*) echo "usage: workerd-patched.sh [--print-path | --pin <release> | <os>-<arch>...]" >&2; exit 2 ;;
	*) TARGETS="$TARGETS $a" ;;
	esac
done
[ -n "$TARGETS" ] || TARGETS=$(here)

eval "$(node -e '
const p = require("./" + process.argv[1]);
for (const k of ["repo", "release", "workerd", "commit", "sha256sums"]) console.log(`PIN_${k.toUpperCase()}=${JSON.stringify(p[k])}`);
console.log(`PIN_TARGETS=${JSON.stringify(p.targets.join(" "))}`);
' "$PIN")"
REPO=$PIN_REPO
RELEASE=$PIN_RELEASE
[ "$PIN_WORKERD" = "$VERSION" ] ||
	die "$PIN pins $RELEASE (workerd $PIN_WORKERD), but package-lock.json pins workerd $VERSION: rebase the patches in $REPO and pin its new release (docs/RELEASING.md)"

[ -n "$PIN_SHA256SUMS" ] ||
	die "$PIN names $RELEASE but not its SHA256SUMS yet: once the fork has published it, run scripts/workerd-patched.sh --pin $RELEASE"

# The release's shared files, kept per release and checked on every run.
REL=$OUTROOT/releases/$RELEASE
SUMS=$REL/SHA256SUMS
mkdir -p "$REL"
[ -f "$SUMS" ] && [ "$(sha256 "$SUMS")" = "$PIN_SHA256SUMS" ] || fetch SHA256SUMS "$SUMS"
[ "$(sha256 "$SUMS")" = "$PIN_SHA256SUMS" ] || die "$RELEASE: SHA256SUMS is not the one $PIN pins"
# get <file>: a release file in $REL, downloaded unless it is there already, checked.
get() {
	want=$(sumof "$1")
	[ -n "$want" ] || die "$RELEASE has no $1"
	[ -f "$REL/$1" ] && [ "$(sha256 "$REL/$1")" = "$want" ] || fetch "$1" "$REL/$1"
	[ "$(sha256 "$REL/$1")" = "$want" ] || die "$RELEASE: $1 does not match SHA256SUMS"
}
get manifest.json
node -e '
const m = require(process.argv[1]);
const [release, version, commit] = process.argv.slice(2);
if (m.release !== release || m.workerd !== version || m.commit !== commit) {
  console.error(`workerd-patched: the manifest says ${m.release} (workerd ${m.workerd}, ${m.commit}), the pin ${release} (workerd ${version}, ${commit})`);
  process.exit(1);
}
' "$REL/manifest.json" "$RELEASE" "$VERSION" "$PIN_COMMIT"
PATCHES=$(awk '{ sub(/^\*/, "", $2) } $2 ~ /\.patch$/ { print $2 }' "$SUMS" | sort)
[ -n "$PATCHES" ] || die "$RELEASE has no patches"
for p in $PATCHES; do get "$p"; done

for t in $TARGETS; do
	case " $PIN_TARGETS " in *" $t "*) ;; *) die "$RELEASE has no build for $t" ;; esac
	get "workerd-cluster-$t"
	out=$OUTROOT/$t
	rm -rf "$out.tmp"
	mkdir -p "$out.tmp/patches"
	cp "$REL/workerd-cluster-$t" "$out.tmp/workerd-cluster"
	chmod 755 "$out.tmp/workerd-cluster"
	cp "$REL/manifest.json" "$out.tmp/manifest.json"
	for p in $PATCHES; do cp "$REL/$p" "$out.tmp/patches/"; done
	rm -rf "$out"
	mv "$out.tmp" "$out"
	[ $PRINT = 1 ] || echo "workerd-patched: $out/workerd-cluster ($RELEASE, $t)"
done

if [ $PRINT = 1 ]; then
	t=$(here)
	[ -x "$OUTROOT/$t/workerd-cluster" ] || die "no build for $t"
	echo "$OUTROOT/$t/workerd-cluster"
fi
