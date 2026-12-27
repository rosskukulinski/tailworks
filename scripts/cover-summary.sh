#!/bin/sh
# cover-summary.sh <profile> [base]: a Go coverage profile as Markdown: the
# total, the Go files this branch changes, and each package (issue #1186).
#
#   make test-go GO_COVER=/tmp/cover.out
#   sh scripts/cover-summary.sh /tmp/cover.out
#
# ci.yml's test job prints it to the job log and the job summary. It only
# reports: there is no threshold, and low coverage exits 0.
#
# Percentages are of statements, as in `go tool cover -func`, but without
# generated code (*.gen.go), so the total differs from that command's.
# go test counts only a package's own tests towards it, so code that other
# packages' tests or the e2e suites exercise reads low.
#
# The changed files are those in the diff from the merge base with <base>
# (default: origin/master, else master) to HEAD, plus uncommitted work,
# without tests and generated code. One that isn't in the profile shows "-":
# it has no statements, this OS or the build tags leave it out, or test-go
# doesn't cover its package.
#
# A block listed twice counts once, covered if either count is, so the
# profiles of a split test run can be concatenated and passed as one file.
# Exit status: 1 without a readable profile or with an unknown <base>.
set -eu
die() { printf 'cover-summary: %s\n' "$*" >&2; exit 1; }

[ $# -ge 1 ] && [ $# -le 2 ] || die "usage: cover-summary.sh <profile> [base]"
[ -f "$1" ] && [ -r "$1" ] || die "no profile $1"
PROFILE=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
cd "$(git rev-parse --show-toplevel)"
grep -q '^mode: ' "$PROFILE" || die "$1 is not a Go coverage profile"
MOD=$(awk '$1 == "module" { print $2; exit }' go.mod)

if [ $# = 2 ]; then
	git rev-parse -q --verify "$2^{commit}" >/dev/null || die "unknown base $2"
	BASE=$(git merge-base "$2" HEAD) || die "no merge base with $2"
else
	BASE=$(git merge-base origin/master HEAD 2>/dev/null || git merge-base master HEAD 2>/dev/null || true)
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# "<file> <statements> <covered>" per file, paths relative to the repo.
awk -v mod="$MOD/" '
	$1 == "mode:" || NF != 3 { next }
	{
		file = $1; sub(/:[^:]*$/, "", file)
		if (file ~ /\.gen\.go$/) next
		if (index(file, mod) == 1) file = substr(file, length(mod) + 1)
		if (!($1 in stmts)) { stmts[$1] = $2; in_file[$1] = file }
		if ($3 > 0) hit[$1] = 1
	}
	END {
		for (b in stmts) { n[in_file[b]] += stmts[b]; if (b in hit) c[in_file[b]] += stmts[b] }
		for (f in n) print f, n[f], c[f] + 0
	}' "$PROFILE" | LC_ALL=C sort >"$tmp/files"

if [ -n "$BASE" ]; then
	{
		git diff --name-only --diff-filter=d "$BASE" -- '*.go'
		git ls-files --others --exclude-standard -- '*.go'
	} | grep -vE '(_test|\.gen)\.go$' | LC_ALL=C sort -u >"$tmp/changed" || true
fi

PCT='function pct(c, n) { return n ? sprintf("%.1f %%", 100 * c / n) : "-" }'

echo "### Go test coverage"
echo
awk "$PCT"'
	{ n += $2; c += $3 }
	END { printf "**%s** of %d statements, without `*.gen.go`. Each package counts only its own tests. Report only: no threshold.\n", pct(c, n), n }' "$tmp/files"
echo
if [ -z "$BASE" ]; then
	echo "Changed Go files: no base to diff against."
elif [ ! -s "$tmp/changed" ]; then
	echo "No changed Go files (tests and generated code aside)."
else
	echo "| Changed file | Coverage | Statements |"
	echo "| --- | ---: | ---: |"
	awk "$PCT"'
		FILENAME == ARGV[1] { n[$1] = $2; c[$1] = $3; next }
		!($0 in n) { printf "| `%s` | - | - |\n", $0; next }
		{ printf "| `%s` | %s | %d |\n", $0, pct(c[$0], n[$0]), n[$0] }' "$tmp/files" "$tmp/changed"
fi
echo
echo "| Package | Coverage | Statements |"
echo "| --- | ---: | ---: |"
awk '
	{ p = $1; if (!sub(/\/[^\/]*$/, "", p)) p = "."; n[p] += $2; c[p] += $3 }
	END { for (p in n) print p, n[p], c[p] }' "$tmp/files" | LC_ALL=C sort |
	awk "$PCT"'{ printf "| `%s` | %s | %d |\n", $1, pct($3, $2), $2 }'
