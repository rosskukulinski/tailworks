#!/usr/bin/env bash
# Build the tailworks microVM guest rootfs (Linux only; no root needed).
#
#   TARGETARCH=amd64|arm64 guest/build-image.sh [OUT_DIR]   (default: this
#   machine's arch, guest/out/<arch>)
#
# Inputs (all pinned in guest/inputs.sh or the lockfile, so the output is
# byte-for-byte reproducible, and either arch can be built on either arch):
#   - workerd: the npm package @cloudflare/workerd-linux-<arch> at the exact
#     version in package-lock.json (node_modules/ after `npm ci` when it is
#     there, else `npm pack`, sha512-checked against the lockfile);
#   - tw-guestd: built from this repo (CGO off, -trimpath, no build ID);
#   - Node.js (runtime "node" apps in the microVM tier, issue #972): bin/node
#     and its LICENSE from the official nodejs.org linux tarball
#     (NODE_VERSION, sha256-pinned), unmodified; it links the same glibc and
#     the base rootfs's libstdc++ and libgcc_s;
#   - glibc: the shared libraries workerd needs, copied from the Ubuntu
#     24.04 base rootfs tarball for the arch (sha256-pinned). glibc 2.39 >=
#     workerd's floor. BASE_ROOTFS=<dir> uses an extracted rootfs instead
#     (and its CA bundle);
#   - the CA bundle: built from Ubuntu's ca-certificates .deb (sha256-pinned);
#   - the Pyodide bundles Python Workers run on (internal/pyodide/bundles.txt,
#     sha256-checked), read-only in /usr/share/tailworks/pyodide (ADR-055);
#   - mke2fs (e2fsprogs) and its libraries, from the same base rootfs: the
#     macOS (vz) backend has the guest format a new DO volume (the host has
#     no mkfs.ext4; it decrypts, the guest sees plaintext either way).
#
# The image is an ext4 without a journal, every mtime is SOURCE_DATE_EPOCH,
# owners are 0:0, and the UUID and hash seed are fixed. It is mounted
# read-only by every VM (runtime state is tmpfs in the guest). Output:
#   OUT_DIR/rootfs.ext4, OUT_DIR/manifest.json (input + output hashes, and
#   "packages": the Ubuntu packages the image's glibc, mke2fs and CA bundle
#   come from, whose copyright files go in the image's /usr/share/doc;
#   guest/rootfs-packages.sh, issue #102).
#
# There is no tailscale, no tsnet and no key material in the image; the e2e
# suite scans it (and guest memory) to check that.
set -euo pipefail
umask 022 # modes in the image don't depend on the builder's umask

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BASE_ROOTFS=${BASE_ROOTFS:-}
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-1762560000} # 2025-11-08T00:00:00Z
FS_UUID=7b1d6a8e-2c3f-4e5a-9b0c-7d7700000008
GO=${GO:-go}
. "$ROOT/guest/inputs.sh"
guest_arch "${TARGETARCH:-}"
OUT=${1:-$ROOT/guest/out/$GARCH}
[ "$(uname -s)" = Linux ] || { echo "build-image: Linux only (run it in Lima)" >&2; exit 1; }
for t in readelf mkfs.ext4 debugfs sha256sum node openssl; do
  command -v $t >/dev/null || { echo "build-image: needs $t" >&2; exit 1; }
done

WORK=$(mktemp -d /tmp/tw-guest-work.XXXXXX)
STAGE=$WORK/stage
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT" "$STAGE"

# elf_machine FILE: the ELF e_machine as Go's arch name.
elf_machine() {
  case $(readelf -h "$1" | sed -n 's/^ *Machine: *//p') in
    "Advanced Micro Devices X86-64") echo amd64 ;;
    AArch64) echo arm64 ;;
    *) echo unknown ;;
  esac
}

# workerd for the target arch: node_modules when npm installed it (the
# native arch), else the lockfile's tarball via npm pack, integrity-checked.
PKG=@cloudflare/workerd-linux-$NPMARCH
WORKERD_VERSION=$(node -p "require('$ROOT/package-lock.json').packages['node_modules/$PKG'].version")
WORKERD=$ROOT/node_modules/$PKG/bin/workerd
if [ ! -x "$WORKERD" ]; then
  want=$(node -p "require('$ROOT/package-lock.json').packages['node_modules/$PKG'].integrity")
  tgz=$GUEST_CACHE/workerd-linux-$NPMARCH-$WORKERD_VERSION.tgz
  mkdir -p "$GUEST_CACHE"
  if [ ! -f "$tgz" ]; then
    (cd "$WORK" && npm pack --silent "$PKG@$WORKERD_VERSION" >/dev/null) || { echo "build-image: npm pack $PKG@$WORKERD_VERSION failed" >&2; exit 1; }
    mv "$WORK/cloudflare-workerd-linux-$NPMARCH-$WORKERD_VERSION.tgz" "$tgz"
  fi
  got="sha512-$(openssl dgst -sha512 -binary "$tgz" | openssl base64 -A)"
  [ "$got" = "$want" ] || { rm -f "$tgz"; echo "build-image: $PKG integrity mismatch ($got != $want)" >&2; exit 1; }
  mkdir -p "$WORK/workerd"
  tar -xzf "$tgz" -C "$WORK/workerd" package/bin/workerd
  WORKERD=$WORK/workerd/package/bin/workerd
fi
[ "$(elf_machine "$WORKERD")" = "$GARCH" ] || { echo "build-image: $WORKERD is not $GARCH" >&2; exit 1; }

# Node.js: bin/node and LICENSE of the pinned nodejs.org tarball.
eval "node_sha=\$NODE_SHA256_$GARCH"
NODE_TGZ=node-v$NODE_VERSION-linux-$NODEARCH.tar.gz
node_tgz=$(fetch "$NODE_URL/$NODE_TGZ" "$node_sha")
mkdir -p "$WORK/node"
tar -xzf "$node_tgz" -C "$WORK/node" --strip-components=1 "node-v$NODE_VERSION-linux-$NODEARCH/bin/node" "node-v$NODE_VERSION-linux-$NODEARCH/LICENSE"
NODE=$WORK/node/bin/node
[ "$(elf_machine "$NODE")" = "$GARCH" ] || { echo "build-image: $NODE is not $GARCH" >&2; exit 1; }

# The base rootfs: only usr/lib/<triplet> and mke2fs of the pinned
# ubuntu-base tarball.
if [ -n "$BASE_ROOTFS" ]; then
  GLIBC_FROM=$BASE_ROOTFS
else
  eval "base_sha=\$UBUNTU_BASE_SHA256_$GARCH"
  base_tgz=$(fetch "$UBUNTU_BASE_URL/ubuntu-base-$UBUNTU_BASE_VERSION-base-$GARCH.tar.gz" "$base_sha")
  BASE_ROOTFS=$WORK/base
  mkdir -p "$BASE_ROOTFS"
  tar -xzf "$base_tgz" -C "$BASE_ROOTFS" --no-same-owner --no-same-permissions "usr/lib/$LIBDIR" usr/sbin/mke2fs
  # The dpkg database and copyright files: which package (and version) each
  # copied file comes from, for the release's license notices.
  tar -xzf "$base_tgz" -C "$BASE_ROOTFS" --no-same-owner --no-same-permissions var/lib/dpkg/status var/lib/dpkg/info usr/share/doc
  GLIBC_FROM="ubuntu-base-$UBUNTU_BASE_VERSION-base-$GARCH.tar.gz sha256:$base_sha"
fi
[ -d "$BASE_ROOTFS/usr/lib/$LIBDIR" ] || { echo "BASE_ROOTFS=$BASE_ROOTFS has no usr/lib/$LIBDIR" >&2; exit 1; }

# The tailworks release this guest belongs to (ADR-041 §1):
# TW_VERSION from the release build, else <VERSION>-dev. Stamped into
# tw-guestd (its hello reports it) and manifest.json.
TW_GUEST_VERSION=${TW_VERSION:-$(cat "$ROOT/VERSION")-dev}
# tw-guestd: static, reproducible.
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=$GARCH GOFLAGS=-mod=mod \
  $GO build -trimpath -buildvcs=false -ldflags "-s -w -buildid= -X github.com/rosskukulinski/tailworks/internal/version.Version=$TW_GUEST_VERSION" -o "$STAGE/sbin/tw-guestd" ./guest/tw-guestd)
[ "$(elf_machine "$STAGE/sbin/tw-guestd")" = "$GARCH" ] || { echo "build-image: tw-guestd is not $GARCH" >&2; exit 1; }

mkdir -p "$STAGE"/{usr/bin,usr/sbin,usr/lib/$LIBDIR,dev,proc,sys,run,tmp,etc}
ln -s usr/lib "$STAGE/lib"
ln -s usr/bin "$STAGE/bin"
install -m 0755 "$WORKERD" "$STAGE/usr/bin/workerd"
install -m 0755 "$NODE" "$STAGE/usr/bin/node"
mkdir -p "$STAGE/usr/share/doc/nodejs"
install -m 0644 "$WORK/node/LICENSE" "$STAGE/usr/share/doc/nodejs/LICENSE"
install -m 0755 "$BASE_ROOTFS/usr/sbin/mke2fs" "$STAGE/usr/sbin/mke2fs"

# The ELF interpreter workerd asks for: /lib/ld-linux-aarch64.so.1 on arm64,
# /lib64/ld-linux-x86-64.so.2 on amd64 (the x86-64 psABI path).
INTERP=$(readelf -l "$WORKERD" | sed -n 's/.*Requesting program interpreter: \(.*\)]/\1/p')
LDSO=${INTERP##*/}
case $GARCH:$INTERP in
  arm64:/lib/ld-linux-aarch64.so.1)
    ln -s "$LIBDIR/$LDSO" "$STAGE/usr/lib/$LDSO" ;;
  amd64:/lib64/ld-linux-x86-64.so.2)
    mkdir -p "$STAGE/usr/lib64"
    ln -s usr/lib64 "$STAGE/lib64"
    ln -s "../lib/$LIBDIR/$LDSO" "$STAGE/usr/lib64/$LDSO" ;;
  *) echo "build-image: unexpected ELF interpreter '$INTERP' for $GARCH" >&2; exit 1 ;;
esac
NODE_INTERP=$(readelf -l "$NODE" | sed -n 's/.*Requesting program interpreter: \(.*\)]/\1/p')
[ "$NODE_INTERP" = "$INTERP" ] || { echo "build-image: node wants ELF interpreter '$NODE_INTERP', workerd '$INTERP'" >&2; exit 1; }

# The shared libraries workerd, node and mke2fs link, from the base rootfs.
FROM_BASE=(usr/sbin/mke2fs)
for lib in $( (readelf -d "$WORKERD"; readelf -d "$NODE"; readelf -d "$STAGE/usr/sbin/mke2fs") | sed -n 's/.*Shared library: \[\(.*\)\]/\1/p' | sort -u) $LDSO; do
  src=$BASE_ROOTFS/usr/lib/$LIBDIR/$lib
  [ -e "$src" ] || { echo "missing $lib in $BASE_ROOTFS" >&2; exit 1; }
  cp -L "$src" "$STAGE/usr/lib/$LIBDIR/$lib"
  FROM_BASE+=("usr/lib/$LIBDIR/$lib")
  chmod 0755 "$STAGE/usr/lib/$LIBDIR/$lib"
  [ "$(elf_machine "$STAGE/usr/lib/$LIBDIR/$lib")" = "$GARCH" ] || { echo "build-image: $lib is not $GARCH" >&2; exit 1; }
done

# The Pyodide bundles (Python Workers): workerd reads them with
# --pyodide-bundle-disk-cache-dir; the guest has no network to fetch them.
mkdir -p "$STAGE/$PYODIDE_GUEST_DIR"
PYODIDE_JSON=
while read -r pf psha psize; do
  case $pf in '' | '#'*) continue ;; esac
  src=$(fetch "$PYODIDE_URL/$pf" "$psha")
  [ "$(stat -c %s "$src")" = "$psize" ] || { echo "build-image: $pf: size $(stat -c %s "$src"), want $psize" >&2; exit 1; }
  install -m 0444 "$src" "$STAGE/$PYODIDE_GUEST_DIR/$pf"
  PYODIDE_JSON="$PYODIDE_JSON${PYODIDE_JSON:+, }{\"file\": \"$pf\", \"sha256\": \"$psha\"}"
done <"$PYODIDE_LIST"
[ -n "$PYODIDE_JSON" ] || { echo "build-image: no Pyodide bundles in $PYODIDE_LIST" >&2; exit 1; }

# root is tw-guestd (PID 1). workerd runs as the unprivileged workerd user
# (guest/tw-guestd/unpriv_linux.go: workerdUID; its test pins these two
# lines to it), which owns nothing in the image; its HOME is the tmpfs /tmp.
printf 'root:x:0:0:root:/tmp:/sbin/tw-guestd\nworkerd:x:1000:1000:workerd:/tmp:/usr/sbin/nologin\n' >"$STAGE/etc/passwd"
printf 'root:x:0:\nworkerd:x:1000:\n' >"$STAGE/etc/group"
printf 'tw-guest\n' >"$STAGE/etc/hostname"
printf 'hosts: files\n' >"$STAGE/etc/nsswitch.conf"
printf '127.0.0.1 localhost\n' >"$STAGE/etc/hosts"
# workerd refuses to start without a system CA store (it is unused: https
# egress is originated by host netd). With BASE_ROOTFS, its bundle; else the
# Mozilla certificates of the pinned ca-certificates .deb, concatenated in
# C-locale name order (what update-ca-certificates ships, modulo order).
mkdir -p "$STAGE/etc/ssl/certs"
CA=$STAGE/etc/ssl/certs/ca-certificates.crt
if [ -f "$BASE_ROOTFS/etc/ssl/certs/ca-certificates.crt" ]; then
  cp -L "$BASE_ROOTFS/etc/ssl/certs/ca-certificates.crt" "$CA"
  CA_FROM=$GLIBC_FROM
  CA_PKG=
else
  deb=$(fetch "$CA_DEB_URL" "$CA_DEB_SHA256")
  mkdir -p "$WORK/ca"
  if command -v dpkg-deb >/dev/null; then
    dpkg-deb --fsys-tarfile "$deb" | tar -xf - -C "$WORK/ca" ./usr/share/ca-certificates/mozilla ./usr/share/doc/ca-certificates/copyright
  else
    (cd "$WORK/ca" && ar x "$deb" data.tar.zst) && zstd -dc "$WORK/ca/data.tar.zst" | tar -xf - -C "$WORK/ca" ./usr/share/ca-certificates/mozilla ./usr/share/doc/ca-certificates/copyright
  fi
  # ca-certificates_<version>_all.deb: its own source package.
  ca_ver=${CA_DEB#ca-certificates_}
  ca_ver=${ca_ver%%_*}
  mkdir -p "$STAGE/usr/share/doc/ca-certificates"
  install -m 0644 "$WORK/ca/usr/share/doc/ca-certificates/copyright" "$STAGE/usr/share/doc/ca-certificates/copyright"
  CA_PKG='{"package":"ca-certificates","version":"'$ca_ver'","source":"ca-certificates","source_version":"'$ca_ver'","files":["/etc/ssl/certs/ca-certificates.crt"]}'
  n=0
  : >"$CA"
  while IFS= read -r c; do cat "$c" >>"$CA"; n=$((n + 1)); done < <(find "$WORK/ca/usr/share/ca-certificates/mozilla" -name '*.crt' | LC_ALL=C sort)
  [ "$n" -gt 50 ] || { echo "build-image: only $n CA certificates in $CA_DEB" >&2; exit 1; }
  CA_FROM="$CA_DEB sha256:$CA_DEB_SHA256 ($n certificates)"
fi
chmod 0644 "$CA"
: >"$STAGE/etc/resolv.conf" # no DNS: names are resolved by host netd, from the netmap

# The Ubuntu packages behind the files copied from the base rootfs (+ their
# copyright files, into the image), for manifest.json "packages". A
# BASE_ROOTFS without a dpkg database only gets a warning; the pinned
# tarball (every release build) always has one.
set +e
PKGS=$("$ROOT/guest/rootfs-packages.sh" "$BASE_ROOTFS" "$STAGE" "${FROM_BASE[@]}")
rc=$?
set -e
case $rc in
  0) ;;
  3) echo "build-image: WARNING: no package list for $BASE_ROOTFS (release builds need one)" >&2; PKGS= ;;
  *) exit 1 ;;
esac
PACKAGES=$(printf '%s\n%s\n' "$PKGS" "$CA_PKG" | sed '/^$/d; s/^/    /' | sed '$!s/$/,/')

find "$STAGE" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
# ASCII names only (see the directory-hash flag below).
if (cd "$STAGE" && find . | LC_ALL=C grep -q '[^ -~]'); then
  echo "build-image: non-ASCII file names in the image" >&2; exit 1
fi

SIZE_KB=$(( $(du -sk "$STAGE" | cut -f1) * 11 / 10 + 8192 ))
IMG=$OUT/rootfs.ext4
rm -f "$IMG"
E2FSPROGS_FAKE_TIME=$SOURCE_DATE_EPOCH mkfs.ext4 -q -F -t ext4 -O ^has_journal,^metadata_csum_seed \
  -U "$FS_UUID" -E "hash_seed=$FS_UUID,root_owner=0:0,lazy_itable_init=0,nodiscard" \
  -L tw-guest -m 0 -b 4096 -I 256 -d "$STAGE" "$IMG" "${SIZE_KB}k"

# mke2fs -d copies each file's ctime, which touch can't set, and its owner
# (root_owner covers only /): pin them (and the root's) with debugfs so the
# image depends only on its inputs, not on the builder's uid.
TS=$(date -u -d "@$SOURCE_DATE_EPOCH" +%Y%m%d%H%M%S)
N=$(( $(find "$STAGE" | wc -l) + 16 ))
# By inode number: path lookups in debugfs follow symlinks (/lib, /bin).
# atime too: mke2fs reading the staged files bumps it (relatime).
{ for i in $(seq 2 "$N"); do echo "sif <$i> ctime $TS"; echo "sif <$i> atime $TS"; echo "sif <$i> ctime_extra 0"; echo "sif <$i> atime_extra 0"; echo "sif <$i> uid 0"; echo "sif <$i> gid 0"; done
  echo "sif /lost+found mtime $TS"; echo "sif /lost+found atime $TS"; echo "sif /lost+found crtime $TS"
  # mke2fs records the builder's char signedness (signed on x86_64, unsigned
  # on arm64) as the directory-hash flavor. The two hash differently only
  # for name bytes >= 0x80, which the image doesn't have (checked above), so
  # pin "unsigned" (EXT2_FLAGS_UNSIGNED_HASH) and an amd64 and an arm64
  # builder make the same image.
  echo "ssv flags 2"
} >"$WORK/debugfs.cmds"
E2FSPROGS_FAKE_TIME=$SOURCE_DATE_EPOCH debugfs -w -f "$WORK/debugfs.cmds" "$IMG" >/dev/null 2>&1
# debugfs writes only the primary superblock; rewriting the label makes
# tune2fs copy it (with the pinned flags) to the backups too.
E2FSPROGS_FAKE_TIME=$SOURCE_DATE_EPOCH tune2fs -L tw-guest "$IMG" >/dev/null

sha() { sha256_of "$1"; }
cat >"$OUT/manifest.json" <<EOF
{
  "rootfs": "rootfs.ext4",
  "arch": "$GARCH",
  "tw_version": "$TW_GUEST_VERSION",
  "rootfs_sha256": "$(sha "$IMG")",
  "size_bytes": $(stat -c %s "$IMG"),
  "source_date_epoch": $SOURCE_DATE_EPOCH,
  "workerd_version": "$WORKERD_VERSION",
  "workerd_sha256": "$(sha "$WORKERD")",
  "tw_guestd_sha256": "$(sha "$STAGE/sbin/tw-guestd")",
  "glibc_from": "$GLIBC_FROM",
  "libc_sha256": "$(sha "$STAGE/usr/lib/$LIBDIR/libc.so.6")",
  "ca_from": "$CA_FROM",
  "ca_sha256": "$(sha "$CA")",
  "pyodide": [$PYODIDE_JSON],
  "nodejs": {"version": "$NODE_VERSION", "from": "$NODE_TGZ sha256:$node_sha", "url": "$NODE_URL/$NODE_TGZ", "node_sha256": "$(sha "$STAGE/usr/bin/node")", "license": "MIT and bundled third-party licenses: /usr/share/doc/nodejs/LICENSE"},
  "packages": [
$PACKAGES
  ]
}
EOF
echo "built $IMG ($GARCH, $(du -h "$IMG" | cut -f1)), sha256 $(sha "$IMG")"
