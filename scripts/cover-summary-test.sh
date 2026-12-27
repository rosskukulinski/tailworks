#!/bin/sh
# cover-summary-test.sh: scripts/cover-summary.sh on a hand-written profile in
# a throwaway git repo: the total, package and changed-file numbers, *.gen.go
# left out, a repeated block counted once, low coverage exiting 0, and the
# errors. Run: sh scripts/cover-summary-test.sh (make lint does).
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fail() { echo "FAIL: $*" >&2; [ ! -f "$T/out" ] || cat "$T/out" >&2; exit 1; }
summary() { sh "$ROOT/scripts/cover-summary.sh" "$@" >"$T/out" 2>&1; }
has() { grep -qxF -e "$1" "$T/out" || fail "no line: $1"; }
hasnt() { if grep -qF -e "$1" "$T/out"; then fail "unexpected: $1"; fi; }

git init -q -b master "$T/repo"
cd "$T/repo"
git config user.name test
git config user.email test@example.com
git config commit.gpgsign false
mkdir -p a/sub b
echo 'module example.com/m' >go.mod
for f in main.go a/a.go a/a.gen.go a/sub/s.go b/old.go b/gone.go; do echo 'package x' >"$f"; done
git add .
git commit -qm base

cat >"$T/cover.out" <<'PROFILE'
mode: atomic
example.com/m/main.go:1.1,2.2 1 0
example.com/m/a/a.go:1.1,2.2 3 7
example.com/m/a/a.go:3.1,4.2 1 0
example.com/m/a/a.gen.go:1.1,2.2 1000 0
example.com/m/a/sub/s.go:1.1,2.2 2 0
example.com/m/b/old.go:1.1,2.2 5 1
mode: atomic
example.com/m/a/a.go:1.1,2.2 3 0
example.com/m/a/sub/s.go:1.1,2.2 2 1
PROFILE

summary "$T/cover.out" || fail "exit $? on master"
has 'No changed Go files (tests and generated code aside).'

git checkout -qb work
echo '// changed' | tee -a a/a.go a/a.gen.go >/dev/null
echo 'package x' >a/a_test.go
echo 'package x' >b/tagged.go
git rm -q b/gone.go
git add .
git commit -qm work
echo '// uncommitted' >>main.go
echo 'package x' >b/untracked.go
# A change on master after the branch point isn't this branch's.
git worktree add -q "$T/master" master
echo '// later' >>"$T/master/b/old.go"
git -C "$T/master" commit -qam later

for base in "" master; do
	# shellcheck disable=SC2086 # no base is no argument
	summary "$T/cover.out" $base || fail "exit $? with base '$base'"
	# 3 + 2 + 5 of 12: a.go's first block and s.go's are each listed twice.
	has '**83.3 %** of 12 statements, without `*.gen.go`. Each package counts only its own tests. Report only: no threshold.'
	has '| `.` | 0.0 % | 1 |'
	has '| `a` | 75.0 % | 4 |'
	has '| `a/sub` | 100.0 % | 2 |'
	has '| `b` | 100.0 % | 5 |'
	has '| `a/a.go` | 75.0 % | 4 |'
	has '| `main.go` | 0.0 % | 1 |'
	has '| `b/tagged.go` | - | - |'
	has '| `b/untracked.go` | - | - |'
	hasnt 'a.gen.go'
	hasnt 'a_test.go'
	hasnt 'gone.go'
	hasnt 'old.go'
done

if summary "$T/nosuch.out"; then fail "a missing profile passed"; fi
has "cover-summary: no profile $T/nosuch.out"
if summary go.mod; then fail "a file that is no profile passed"; fi
has 'cover-summary: go.mod is not a Go coverage profile'
if summary "$T/cover.out" nosuch; then fail "an unknown base passed"; fi
has 'cover-summary: unknown base nosuch'
echo "cover-summary-test: ok"
