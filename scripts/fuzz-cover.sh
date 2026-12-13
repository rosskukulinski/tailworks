#!/bin/sh
# fuzz-cover.sh (make fuzz-cover): statement coverage of the package under
# test from a fuzz target's corpus, per function (issue #935;
# security/audit-2026-12/fuzzing.md §2.8).
#
#   make fuzz-cover FUZZ=FuzzCanonicalPath       one target
#   make fuzz-cover FUZZ='FuzzBlocked FuzzDNS'   several (names, or pkg/Name)
#   make fuzz-cover                               every target (same discovery
#                                                 as scripts/fuzz.sh)
#   FUZZ_COVER_MIN=90                             mark functions under this
#                                                 percentage (the §2.8 target)
#   FUZZ_COVER_ALL=1                              list the functions the target
#                                                 never reached too
#   FUZZ_COVERPKG=./hostd/...,./mgmt/...          measure these packages
#                                                 (-coverpkg) instead of the
#                                                 harness's own, for a
#                                                 differential harness that
#                                                 lives apart from the code it
#                                                 exercises (mgmt's
#                                                 FuzzChainHashAgreement and
#                                                 hostd's ChainHash)
#
# `go test -run '^Fuzz…$'` replays a target's seeds (f.Add and the committed
# testdata/fuzz/<Fuzz>/ inputs) but not the corpus the engine grew under
# $(go env GOCACHE)/fuzz/<import path>/<Fuzz>/. For each target the script
# copies that corpus into the package's testdata/fuzz/<Fuzz>/, runs
#
#   go test -count=1 -run '^<Fuzz>$' -coverprofile=… ./<pkg>/
#
# removes exactly the files it added, and prints `go tool cover -func` for
# the package: the functions the corpus reached, with those under
# FUZZ_COVER_MIN marked `<`, a count of the ones it never reached, and the
# package total. The seed run's own result is reported too (it is lenient
# unless TW_FUZZ_STRICT is set; coverage is measured either way).
#
# A bigger corpus is the point, so fuzz first: `make fuzz FUZZ=<name>
# FUZZ_TIME=60s`. Exit status: 1 if some target produced no profile (the
# package did not build, or the name is unknown).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
export GOTOOLCHAIN=local

FUZZ=${FUZZ:-}
FUZZ_COVER_MIN=${FUZZ_COVER_MIN:-90}
MOD=$(go list -m)
CACHE="$(go env GOCACHE)/fuzz/$MOD"

die() { printf 'fuzz-cover: %s\n' "$*" >&2; exit 2; }

tmp=$(mktemp -d)
added="$tmp/added"   # files copied into testdata, removed on exit
madedirs="$tmp/dirs" # directories created for them, deepest first
: >"$added"
: >"$madedirs"
cleanup() {
	while read -r f; do rm -f "$f"; done <"$added"
	while read -r d; do rmdir "$d" 2>/dev/null || true; done <"$madedirs"
	rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

# Discovery, as in fuzz.sh.
all=""
for pkg in $(git grep -l --untracked '^func Fuzz' -- '*_test.go' | xargs -n1 dirname | LC_ALL=C sort -u); do
	if ! out=$(go test -list '^Fuzz' "./$pkg/" 2>&1); then
		printf '%s\n' "$out" >&2
		die "go test -list failed in ./$pkg/"
	fi
	for name in $(printf '%s\n' "$out" | grep '^Fuzz' || true); do
		all="$all
$pkg $name"
	done
done
all=$(printf '%s\n' "$all" | sed '/^$/d' | LC_ALL=C sort)
wanted() {
	[ -n "$FUZZ" ] || return 0
	for w in $FUZZ; do
		if [ "$w" = "$2" ] || [ "$w" = "$1/$2" ]; then return 0; fi
	done
	return 1
}
run=""
while read -r pkg name; do
	wanted "$pkg" "$name" && run="$run
$pkg $name"
done <<EOF
$all
EOF
run=$(printf '%s\n' "$run" | sed '/^$/d')
[ -n "$run" ] || die "no target matches FUZZ='$FUZZ'; the targets are:
$all"

# stage pkg name: copy the cached corpus into testdata; prints "cached committed" counts.
stage() {
	dir="$1/testdata/fuzz/$2"
	committed=$(ls "$dir" 2>/dev/null | wc -l | tr -d ' ')
	cached=0
	if [ -d "$CACHE/$1/$2" ]; then
		# Create only what is missing, deepest last, so cleanup can rmdir it in reverse.
		for d in "$1/testdata" "$1/testdata/fuzz" "$dir"; do
			if [ ! -d "$d" ]; then
				mkdir "$d"
				{ echo "$d"; cat "$madedirs"; } >"$madedirs.new" && mv "$madedirs.new" "$madedirs"
			fi
		done
		for f in "$CACHE/$1/$2"/*; do
			[ -f "$f" ] || continue
			b=$(basename "$f")
			[ -e "$dir/$b" ] && continue # a committed seed with the same hash
			cp "$f" "$dir/$b"
			echo "$dir/$b" >>"$added"
			cached=$((cached + 1))
		done
	fi
	echo "$cached $committed"
}
unstage() {
	cleanup_dirs=$(cat "$madedirs")
	while read -r f; do rm -f "$f"; done <"$added"
	for d in $cleanup_dirs; do rmdir "$d" 2>/dev/null || true; done
	: >"$added"
	: >"$madedirs"
}

rc=0
while read -r pkg name; do
	[ -n "$pkg" ] || continue
	counts=$(stage "$pkg" "$name")
	profile="$tmp/$name.cover"
	log="$tmp/$name.log"
	set +e
	# shellcheck disable=SC2086 # FUZZ_COVERPKG is empty or one flag value
	go test -count=1 -run "^$name\$" -coverprofile="$profile" \
		${FUZZ_COVERPKG:+-coverpkg="$FUZZ_COVERPKG"} "./$pkg/" >"$log" 2>&1
	seeds=$?
	set -e
	unstage
	verdict=pass
	[ "$seeds" = 0 ] || verdict="FAIL (exit $seeds)"
	printf '== %s ./%s/  corpus: %s cached + %s committed inputs (plus f.Add seeds); seed run: %s\n' \
		"$name" "$pkg" "${counts% *}" "${counts#* }" "$verdict"
	if [ ! -s "$profile" ]; then
		sed 's/^/   /' "$log"
		echo "   no coverage profile written"
		rc=1
		continue
	fi
	go tool cover -func="$profile" | awk -v mod="$MOD/" -v min="$FUZZ_COVER_MIN" -v all="${FUZZ_COVER_ALL:-}" '
		{ pct = $NF; sub(/%$/, "", pct) }
		$1 == "total:" { total = $NF; next }
		pct + 0 == 0 && all == "" { unreached++; next }
		{
			loc = $1; sub("^" mod, "", loc)
			mark = (pct + 0 < min + 0) ? "<" : " "
			printf "   %s %6s  %-28s %s\n", mark, $NF, $2, loc
		}
		END {
			if (unreached) printf "   %d function(s) not reached by this target (FUZZ_COVER_ALL=1 lists them)\n", unreached
			printf "   total (statements): %s   (< marks functions under %s%%)\n", total, min
		}'
done <<EOF
$run
EOF
exit $rc
