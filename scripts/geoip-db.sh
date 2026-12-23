#!/bin/sh
# geoip-db.sh: fetch the IP geolocation database releases ship as
# share/tailworks/geoip/dbip-city-lite.mmdb (ADR-geoip): DB-IP's IP to City
# Lite, CC BY 4.0, "IP geolocation by DB-IP.com". tw-hostd uses it for the
# request.cf geolocation fields of public (Funnel) requests.
# scripts/geoip-db.json pins one monthly edition.
#
#   sh scripts/geoip-db.sh               fetch and verify the pinned edition;
#                                        prints the .mmdb's path
#   sh scripts/geoip-db.sh --pin YYYY-MM pin an edition (writes
#                                        scripts/geoip-db.json)
#
# Output: ${TW_GEOIP_DIR:-dist/geoip}/dbip-city-lite.mmdb and geoip.json (the
# pin), which scripts/release.sh copies into every tarball. The download is
# cached in dist/cache.
#
# The pin holds the SHA-256 of both the download (.mmdb.gz) and the
# unpacked file, so an edition can't change under a pin. DB-IP only keeps
# the last few months' editions for download: when the pinned one is gone,
# the release stops here; pin the current month (`--pin`, then commit the
# JSON), which also keeps the shipped data fresh.
# TW_GEOIP_URL replaces https://download.db-ip.com/free (a test can point
# it at a directory: file:///...).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
PIN=scripts/geoip-db.json
BASE=${TW_GEOIP_URL:-https://download.db-ip.com/free}
OUT=${TW_GEOIP_DIR:-$ROOT/dist/geoip}
CACHE=$ROOT/dist/cache

die() { echo "geoip-db: $*" >&2; exit 1; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
fetch() { curl -fsSL --retry 3 -o "$2.tmp" "$1" && mv "$2.tmp" "$2" || { rm -f "$2.tmp"; die "cannot download $1 (DB-IP keeps only recent editions: pin the current month with --pin YYYY-MM)"; }; }

if [ "${1:-}" = --pin ]; then
	[ $# = 2 ] || die "usage: geoip-db.sh --pin YYYY-MM"
	case $2 in [0-9][0-9][0-9][0-9]-[0-9][0-9]) ;; *) die "usage: geoip-db.sh --pin YYYY-MM" ;; esac
	month=$2
	name=dbip-city-lite-$month.mmdb.gz
	mkdir -p "$CACHE"
	fetch "$BASE/$name" "$CACHE/$name"
	tmp=$(mktemp)
	trap 'rm -f "$tmp"' EXIT
	gzip -dc "$CACHE/$name" >"$tmp"
	cat >"$PIN" <<EOF
{
  "source": "DB-IP IP to City Lite",
  "license": "CC-BY-4.0",
  "month": "$month",
  "url": "https://download.db-ip.com/free/$name",
  "gz_sha256": "$(sha256 "$CACHE/$name")",
  "sha256": "$(sha256 "$tmp")"
}
EOF
	echo "geoip-db: pinned $month in $PIN ($(wc -c <"$tmp" | tr -d ' ') bytes unpacked)"
	exit 0
fi
[ $# = 0 ] || die "usage: geoip-db.sh [--pin YYYY-MM]"

field() { node -p "require('./$PIN').$1"; }
month=$(field month)
gzsum=$(field gz_sha256)
sum=$(field sha256)
name=dbip-city-lite-$month.mmdb.gz
mkdir -p "$CACHE" "$OUT"
if [ ! -f "$CACHE/$name" ] || [ "$(sha256 "$CACHE/$name")" != "$gzsum" ]; then
	fetch "$BASE/$name" "$CACHE/$name"
fi
[ "$(sha256 "$CACHE/$name")" = "$gzsum" ] || die "$name does not match the pin's gz_sha256 (DB-IP changed the edition? re-pin with --pin $month and review)"
if [ ! -f "$OUT/dbip-city-lite.mmdb" ] || [ "$(sha256 "$OUT/dbip-city-lite.mmdb")" != "$sum" ]; then
	gzip -dc "$CACHE/$name" >"$OUT/dbip-city-lite.mmdb.tmp"
	mv "$OUT/dbip-city-lite.mmdb.tmp" "$OUT/dbip-city-lite.mmdb"
fi
[ "$(sha256 "$OUT/dbip-city-lite.mmdb")" = "$sum" ] || die "the unpacked $name does not match the pin's sha256"
cp "$PIN" "$OUT/geoip.json"
echo "$OUT/dbip-city-lite.mmdb"
