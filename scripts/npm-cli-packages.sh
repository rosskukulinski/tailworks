#!/bin/sh
# npm-cli-packages.sh <version> <dist dir> <out dir> [targets…]: the npm
# platform packages of the tw CLI (issue #240), made from the release
# tarballs, so npm ships exactly the binaries the GitHub release does.
#
#   <out dir>/cli-<os>-<arch>/   @tailworks/cli-<os>-<arch>, ready for npm publish
#   <out dir>/vm-<os>-<arch>/    @tailworks/vm-<os>-<arch>, the microVM guest
#                                (opt-in, issue #759), ready for npm publish
#
# <dist dir> holds tailworks-<version>-<target>.tar.gz and SHA256SUMS (what
# scripts/release.sh writes, and what the GitHub release carries).
# SHA256SUMS must be signed by a pinned release key
# (internal/releasesig/allowed_signers; TW_RELEASE_SIGNERS overrides, for
# tests) unless the version is a local build ("x.y.z-…"), and each tarball
# must match it. Default targets: darwin-arm64 linux-arm64 linux-amd64, the
# ones js/cli/tailworks lists as optionalDependencies.
#
# Each package is the extracted tarball (bin/, share/tailworks, VERSION,
# LICENSE, THIRD_PARTY_NOTICES, INSTALL.md) without:
#   - install.sh, SHA256SUMS(.sig): npm installs it, and npm's integrity
#     and provenance cover it;
#   - share/tailworks/vm, the microVM guest (kernel + rootfs, and on Linux
#     firecracker + jailer; ~265 MB), which most installs don't need;
# and with release.json's "microvm" false and "install":"npm", plus a
# package.json with "os"/"cpu" (and "libc" on Linux) so npm installs it only
# where it runs. tw recognises the package.json (internal/npminstall).
#
# The guest goes in its own package, @tailworks/vm-<os>-<arch> (ADR-041
# "npm: the microVM guest"): vm/ is the tarball's share/tailworks/vm as it
# is, plus LICENSE, THIRD_PARTY_NOTICES and VERSION, at the same version and
# with the same os/cpu/libc. `npm install -g @tailworks/vm-<os>-<arch>` adds
# it; tw finds it beside the platform package and uses it only at its own
# version (internal/npminstall/vm.go). A release tarball must have the
# guest; a local build ("x.y.z-…") without one gets no guest package.
set -eu
V=${1:?usage: npm-cli-packages.sh <version> <dist dir> <out dir> [targets…]}
V=${V#v}
DIST=$(cd "${2:?dist dir}" && pwd)
OUT=${3:?out dir}
shift 3
TARGETS=${*:-darwin-arm64 linux-arm64 linux-amd64}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
die() { echo "npm-cli-packages: $*" >&2; exit 1; }

[ -f "$DIST/SHA256SUMS" ] || die "$DIST/SHA256SUMS missing"
if [ -f "$DIST/SHA256SUMS.sig" ]; then
	ssh-keygen -Y verify -f "${TW_RELEASE_SIGNERS:-$ROOT/internal/releasesig/allowed_signers}" -I tw-release -n tw-release \
		-s "$DIST/SHA256SUMS.sig" <"$DIST/SHA256SUMS" >/dev/null || die "$DIST/SHA256SUMS.sig does not verify against a pinned release key"
else
	case $V in
	*-*) echo "npm-cli-packages: WARNING: $V is a local build with no SHA256SUMS.sig: not signature-checked" ;;
	*) die "$DIST/SHA256SUMS is not signed (no SHA256SUMS.sig): a release's npm packages come from its signed tarballs" ;;
	esac
fi

for t in $TARGETS; do
	os=${t%-*}
	arch=${t#*-}
	name=tailworks-$V-$t
	tgz=$DIST/$name.tar.gz
	[ -f "$tgz" ] || die "$tgz missing"
	(cd "$DIST" && grep " $name.tar.gz\$" SHA256SUMS | sha256 -c - >/dev/null) || die "$name.tar.gz does not match SHA256SUMS"
	pkg=$OUT/cli-$t
	vmpkg=$OUT/vm-$t
	rm -rf "$pkg" "$vmpkg" "$OUT/.x"
	mkdir -p "$OUT/.x"
	tar -xzf "$tgz" -C "$OUT/.x"
	[ -d "$OUT/.x/$name" ] || die "$tgz has no $name/"
	mv "$OUT/.x/$name" "$pkg"
	rm -rf "$OUT/.x"
	rm -rf "$pkg/install.sh" "$pkg/SHA256SUMS" "$pkg/SHA256SUMS.sig"
	if [ -f "$pkg/share/tailworks/vm/vmlinux" ] && [ -f "$pkg/share/tailworks/vm/rootfs.ext4" ]; then
		mkdir -p "$vmpkg"
		mv "$pkg/share/tailworks/vm" "$vmpkg/vm"
		for f in LICENSE THIRD_PARTY_NOTICES VERSION; do
			[ ! -f "$pkg/$f" ] || cp "$pkg/$f" "$vmpkg/"
		done
	else
		case $V in
		*-*) echo "npm-cli-packages: WARNING: $name has no microVM guest (share/tailworks/vm): no @tailworks/vm-$t package" ;;
		*) die "$name has no microVM guest (share/tailworks/vm/vmlinux, rootfs.ext4): a release's tarballs carry it" ;;
		esac
	fi
	rm -rf "$pkg/share/tailworks/vm"
	[ -x "$pkg/bin/tw" ] && [ -x "$pkg/bin/workerd" ] || die "$name: no bin/tw or bin/workerd"
	[ "$(cat "$pkg/VERSION")" = "$V" ] || die "$name: VERSION is $(cat "$pkg/VERSION"), want $V"
	node - "$pkg" "$V" "$os" "$arch" "$vmpkg" <<'EOF'
const fs = require("node:fs");
const path = require("node:path");
const [dir, version, os, arch, vmdir] = process.argv.slice(2);
const rj = path.join(dir, "share", "tailworks", "release.json");
const rel = JSON.parse(fs.readFileSync(rj, "utf8"));
if (rel.os !== os || rel.arch !== arch || rel.version !== version) {
  console.error(`npm-cli-packages: ${rj} is ${rel.version} ${rel.os}-${rel.arch}, want ${version} ${os}-${arch}`);
  process.exit(1);
}
rel.microvm = false; // the guest is the @tailworks/vm-<os>-<arch> package
rel.install = "npm";
fs.writeFileSync(rj, JSON.stringify(rel) + "\n");
const files = fs.readdirSync(dir).filter((f) => f !== "package.json" && f !== "README.md").sort();
const p = {
  name: `@tailworks/cli-${os}-${arch}`,
  version,
  description: `The tailworks CLI (tw) and its daemons, workerd and bundler for ${os}-${arch}: installed by the "tailworks" package`,
  // npm (and node) call amd64 "x64".
  os: [os],
  cpu: [arch === "amd64" ? "x64" : arch],
  ...(os === "linux" ? { libc: ["glibc"] } : {}),
  files,
  preferUnplugged: true,
  publishConfig: { access: "public" },
  repository: { type: "git", url: "git+https://github.com/rosskukulinski/tailworks.git" },
  homepage: "https://github.com/rosskukulinski/tailworks#readme",
  bugs: "https://github.com/rosskukulinski/tailworks/issues",
  license: "BSD-3-Clause",
};
fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify(p, null, 2) + "\n");
fs.writeFileSync(
  path.join(dir, "README.md"),
  `# ${p.name}\n\nThe [tailworks](https://github.com/rosskukulinski/tailworks) CLI for ${os}-${arch}, from the ${version} release tarball (without the microVM guest: that is @tailworks/vm-${os}-${arch}).\n\nDon't install this package directly: install \`tailworks\` (\`npm install -g tailworks\`, or \`npx tailworks …\`), which picks the package for your platform.\n`,
);
if (fs.existsSync(vmdir)) {
  const v = {
    ...p,
    name: `@tailworks/vm-${os}-${arch}`,
    description: `The tailworks microVM guest (kernel and image${os === "linux" ? ", Firecracker and the jailer" : ""}) for ${os}-${arch}: the microVM tier and containers for an npm install of tailworks`,
    // The kernel (GPL-2.0), the image's packages and Firecracker are
    // third-party: THIRD_PARTY_NOTICES and vm/*-SOURCE.md say which.
    license: "SEE LICENSE IN THIRD_PARTY_NOTICES",
    files: fs.readdirSync(vmdir).filter((f) => f !== "package.json" && f !== "README.md").sort(),
  };
  fs.writeFileSync(path.join(vmdir, "package.json"), JSON.stringify(v, null, 2) + "\n");
  fs.writeFileSync(
    path.join(vmdir, "README.md"),
    `# ${v.name}\n\nThe microVM guest of the [tailworks](https://github.com/rosskukulinski/tailworks) ${version} release for ${os}-${arch}: the release tarball's \`share/tailworks/vm\`, for an npm install of tailworks. It gives that install the microVM tier and containers.\n\nInstall it at the same version as tailworks:\n\n    npm install -g tailworks@${version} ${v.name}@${version}\n\nthen \`tw down && tw up\`, and \`tw doctor\` shows the microVM tier. tw uses the guest only when its version is tailworks' own; upgrade both together. See [docs/INSTALL.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/INSTALL.md).\n`,
  );
}
EOF
	# npm pack leaves out some files wherever they are (.npmignore,
	# .gitignore, .npmrc, …) and honours a nested .npmignore. Every file
	# that matters must survive: compare the pack list with the payload.
	for p in "$pkg" "$vmpkg"; do
		[ -d "$p" ] || continue
		(cd "$p" && npm pack --dry-run --json 2>/dev/null) | node -e '
const fs = require("node:fs"), path = require("node:path");
const dir = process.argv[1];
const packed = new Set(JSON.parse(fs.readFileSync(0, "utf8"))[0].files.map((f) => f.path));
const dropOK = new Set([".npmignore", ".gitignore", ".npmrc", ".DS_Store", "npm-debug.log"]);
const lost = [];
(function walk(d) {
  for (const e of fs.readdirSync(path.join(dir, d), { withFileTypes: true })) {
    const rel = d ? d + "/" + e.name : e.name;
    if (e.isDirectory()) walk(rel);
    else if (!packed.has(rel) && !dropOK.has(e.name)) lost.push(rel);
  }
})("");
if (lost.length) {
  console.error("npm-cli-packages: npm pack would leave out " + lost.length + " files of " + dir + ":\n  " + lost.slice(0, 20).join("\n  "));
  process.exit(1);
}
console.log("npm-cli-packages: npm pack keeps all " + packed.size + " files");
' "$p"
		echo "npm-cli-packages: $p ($(du -sk "$p" | awk '{printf "%.0f MB", $1/1024}') unpacked)"
	done
done
