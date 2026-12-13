#!/bin/sh
# fuzz.sh (make fuzz): run every Go fuzz target (`func Fuzz*` in a
# *_test.go) for FUZZ_TIME each, in strict mode, and report the crashers
# (issue #933; security/audit-2026-12/fuzzing.md §2.4).
#
#   make fuzz                          every target, FUZZ_TIME=15s each
#   make fuzz FUZZ=FuzzCanonicalPath   these targets only (names, or pkg/Name,
#                                      space-separated); FUZZ_TIME=60s for a
#                                      real campaign before `make fuzz-cover`
#   make fuzz FUZZ_TIME=120s FUZZ_SHARDS=3 FUZZ_SHARD=1
#                                      the second of three slices of the sorted
#                                      target list (nightly.yml runs the three
#                                      in parallel)
#   FUZZ_RACE=1 make fuzz              under the race detector (about ten times
#                                      slower; for the concurrent targets)
#   FUZZ_PARALLEL=n                    fuzzing workers per target (default 4)
#
# Discovery: `git grep -l --untracked '^func Fuzz'` names the packages
# (tracked files and ones not yet added), then `go test -list '^Fuzz'` names
# the targets in each (a build-tagged file is listed only where it builds).
# Each target runs on its own, since Go takes one -fuzz target per
# invocation:
#
#   TW_FUZZ_STRICT=1 go test -run '^$' -fuzz '^<Fuzz>$' -fuzztime=$FUZZ_TIME \
#       -fuzzminimizetime=10s -parallel 4 ./<pkg>/
#
# Strict mode makes a harness fail on a divergence it would otherwise only
# log, so a known gap counts as a finding here and only the seed run in
# `make test` is lenient. TW_FUZZ_STRICT= (set but empty) in the environment
# turns it off, to fuzz a target with a known open gap for other crashes.
#
# A crash leaves its input in <pkg>/testdata/fuzz/<Fuzz>/<hash>; that is
# Go's convention, and the seed run fails on it until the bug is fixed. The
# script copies every new input and every target's log into fuzz-artifacts/
# (nightly.yml uploads that directory), writes fuzz-artifacts/summary.md,
# prints the `go test` line that replays each input, and exits 1 after all
# targets ran, not at the first failure. Don't commit a crasher before its
# fix lands: testdata/fuzz is the regression corpus (fuzzing.md §2.1).
#
# Skip list: a target whose strict seed run fails on an open finding is in
# SKIP below with its issue, is reported as SKIP and does not run. Remove
# the line when the fix lands. Naming the target in FUZZ runs it anyway.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
export GOTOOLCHAIN=local

# <pkg> <Fuzz> <issue> <why>, one per line.
SKIP='
hostd FuzzTailBody #1036 a tenant timestamp past the year 9999 makes the record unmarshalable and emit drops it: committed seed fails strict
hostd/bundle FuzzStripJSONC #922 StripJSONC accepts what hujson refuses (FZ-02): the strict differential fails on committed seeds
hostd/vm/helperapi FuzzParseRights #1013 ParseUnixRights panics on a cmsg data length not a multiple of 4: committed seed fails strict
hostd/vm/helperapi FuzzReadRequest #1021 an empty packet with rights reads as EOF and leaks its descriptors: committed seed fails strict
mgmt FuzzBundleTar #1005 mgmt reads config files hostd does not (by base name, from refused tars; gzip is #1006): the gates fail on committed seeds
mgmt FuzzV1Spec #1045 the spec differential fails on committed seeds: spec-invalid requests mgmt accepts (the #970 measurement) and the kvwire 500 (#1046)
'

FUZZ_TIME=${FUZZ_TIME:-15s}
FUZZ_SHARDS=${FUZZ_SHARDS:-1}
FUZZ_SHARD=${FUZZ_SHARD:-0}
FUZZ_PARALLEL=${FUZZ_PARALLEL:-4}
FUZZ_ARTIFACTS=${FUZZ_ARTIFACTS:-fuzz-artifacts}
FUZZ=${FUZZ:-}
race=""
[ "${FUZZ_RACE:-}" = "" ] || race="-race"
# Unset: strict. Set to anything, even empty: as given.
export TW_FUZZ_STRICT="${TW_FUZZ_STRICT-1}"
fuzzcache="$(go env GOCACHE)/fuzz"

die() { printf 'fuzz: %s\n' "$*" >&2; exit 2; }
case "$FUZZ_SHARDS" in *[!0-9]* | "") die "FUZZ_SHARDS must be a number: $FUZZ_SHARDS" ;; esac
case "$FUZZ_SHARD" in *[!0-9]* | "") die "FUZZ_SHARD must be a number: $FUZZ_SHARD" ;; esac
[ "$FUZZ_SHARD" -lt "$FUZZ_SHARDS" ] || die "FUZZ_SHARD=$FUZZ_SHARD is not below FUZZ_SHARDS=$FUZZ_SHARDS"
case "$FUZZ_ARTIFACTS" in
"" | / | . | .. | "$HOME" | "$ROOT") die "FUZZ_ARTIFACTS=$FUZZ_ARTIFACTS: refusing to clear it" ;;
esac

# 1. Discover: "pkg Fuzz" lines, sorted, so every shard sees the same list.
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
[ -n "$all" ] || die "no Fuzz* targets found"

wanted() { # pkg name: named in FUZZ (an empty FUZZ names everything)
	[ -n "$FUZZ" ] || return 0
	for w in $FUZZ; do
		if [ "$w" = "$2" ] || [ "$w" = "$1/$2" ]; then return 0; fi
	done
	return 1
}
skipped() { # pkg name: prints the skip-list entry's issue and reason, or fails
	printf '%s\n' "$SKIP" | awk -v p="$1" -v n="$2" '
		$1 == p && $2 == n { $1 = ""; $2 = ""; sub(/^ +/, ""); print; found = 1 }
		END { exit !found }'
}

# 2. This shard's slice: every FUZZ_SHARDS-th target from FUZZ_SHARD.
run=""
i=0
while read -r pkg name; do
	if [ $((i % FUZZ_SHARDS)) -eq "$FUZZ_SHARD" ] && wanted "$pkg" "$name"; then
		run="$run
$pkg $name"
	fi
	i=$((i + 1))
done <<EOF
$all
EOF
run=$(printf '%s\n' "$run" | sed '/^$/d')
total=$(printf '%s\n' "$all" | wc -l | tr -d ' ')
n=$(printf '%s\n' "$run" | sed '/^$/d' | wc -l | tr -d ' ')
if [ -n "$FUZZ" ] && [ "$n" = 0 ]; then
	die "no target matches FUZZ='$FUZZ'; the targets are:
$all"
fi
if [ "${FUZZ_LIST:-}" != "" ]; then # FUZZ_LIST=1: print this shard's targets and stop
	printf '%s\n' "$run"
	exit 0
fi

rm -rf "$FUZZ_ARTIFACTS"
mkdir -p "$FUZZ_ARTIFACTS"
summary="$FUZZ_ARTIFACTS/summary.md"
mode="strict (TW_FUZZ_STRICT=1)"
[ -n "$TW_FUZZ_STRICT" ] || mode="lenient (TW_FUZZ_STRICT empty)"
say() { printf '%s\n' "$*" | tee -a "$summary"; }
: >"$summary"
say "fuzz: $n of $total targets (shard $FUZZ_SHARD of $FUZZ_SHARDS), FUZZ_TIME=$FUZZ_TIME, -parallel $FUZZ_PARALLEL${race:+ $race}, $mode"

# 3. Run each target and collect what it found.
passed=0
failed=0
nskipped=0
replays=""
while read -r pkg name; do
	[ -n "$pkg" ] || continue
	if [ -z "$FUZZ" ] && why=$(skipped "$pkg" "$name"); then
		say "SKIP  $pkg $name  ($why)"
		nskipped=$((nskipped + 1))
		continue
	fi
	corpus="$pkg/testdata/fuzz/$name"
	before=" $(ls "$corpus" 2>/dev/null | tr '\n' ' ') "
	log="$FUZZ_ARTIFACTS/$pkg/$name.log"
	mkdir -p "$FUZZ_ARTIFACTS/$pkg"
	printf 'RUN   %s %s\n' "$pkg" "$name"
	t0=$(date +%s)
	set +e
	# shellcheck disable=SC2086 # $race is empty or one flag
	go test -run '^$' -fuzz "^$name\$" -fuzztime="$FUZZ_TIME" -fuzzminimizetime=10s \
		-parallel "$FUZZ_PARALLEL" $race "./$pkg/" >"$log" 2>&1
	rc=$?
	set -e
	secs=$(($(date +%s) - t0))
	execs=$(grep -o 'execs: [0-9]*' "$log" | tail -n 1 | sed 's/execs: //')
	if [ "$rc" = 0 ]; then
		say "PASS  $pkg $name  (${secs}s, ${execs:-0} execs)"
		passed=$((passed + 1))
		continue
	fi
	failed=$((failed + 1))
	new=""
	for f in $(ls "$corpus" 2>/dev/null || true); do
		case "$before" in *" $f "*) ;; *) new="$new $f" ;; esac
	done
	if [ -z "$new" ]; then
		why="the seed run or the engine failed"
		if grep -qF "$fuzzcache" "$log" && grep -q 'no such file or directory' "$log"; then
			# The engine listed its corpus dir at the baseline and a file was
			# gone by the time it fuzzed: a cache trim, or another run of the
			# same target, in the GOCACHE every worktree on the machine shares.
			why="a cached corpus file vanished under the run (\$(go env GOCACHE)/fuzz was trimmed, or another run rewrote it); rerun"
		fi
		say "FAIL  $pkg $name  (${secs}s, exit $rc) no new input: $why; log: $log"
	else
		mkdir -p "$FUZZ_ARTIFACTS/$corpus"
		for f in $new; do
			cp "$corpus/$f" "$FUZZ_ARTIFACTS/$corpus/$f"
			say "FAIL  $pkg $name  (${secs}s, exit $rc) new input: $corpus/$f"
			replays="$replays
  TW_FUZZ_STRICT=$TW_FUZZ_STRICT go test -run '^$name/$f\$' ./$pkg/"
		done
	fi
	say "$(sed -n '/^--- FAIL/,$p' "$log" | head -n 20 | sed 's/^/      /')"
done <<EOF
$run
EOF

say "fuzz: $passed passed, $failed failed, $nskipped skipped (logs and inputs in $FUZZ_ARTIFACTS/)"
if [ -n "$replays" ]; then
	say "replay each new input (untracked under testdata/fuzz; commit it only with its fix):$replays"
fi
[ "$failed" = 0 ]
