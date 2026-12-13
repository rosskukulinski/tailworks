#!/bin/sh
# fuzz-issue.sh <dir>: after a failed `make fuzz` in nightly.yml, open or
# update the one `security` issue "nightly fuzz found a crash" with the run
# URL and the summaries scripts/fuzz.sh wrote (issue #933;
# security/audit-2026-12/fuzzing.md §2.5). Modelled on scripts/v8-check.sh:
# one issue, found by title. Unlike v8-check nothing closes it: a green night
# does not show the crash is gone (fuzzing is random), so it is closed by hand
# once the reproducer is a committed seed under testdata/fuzz/<Fuzz>/ and
# the fix has landed.
#
# <dir> holds the downloaded fuzz-crashes-<shard> artifacts (one
# subdirectory each, or one artifact's contents directly); every summary.md
# under it goes into the report. Needs gh with GH_TOKEN and GH_REPO; RUN_URL
# names the run. FUZZ_ISSUE_DRY=1 prints the body instead of filing it.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

dir=${1:-fuzz-artifacts}
[ -d "$dir" ] || { echo "fuzz-issue: $dir: no such directory (nothing to report)"; exit 0; }
summaries=$(find "$dir" -name summary.md | LC_ALL=C sort)
[ -n "$summaries" ] || { echo "fuzz-issue: no summary.md under $dir (nothing to report)"; exit 0; }

title="nightly fuzz found a crash"
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
{
	echo "Nightly fuzz run on $(date -u +%Y-%m-%d) at ${GITHUB_SHA:-$(git rev-parse HEAD)} found a crash: ${RUN_URL:-(no run URL)}"
	echo
	echo "The crashing inputs and every target's log are the run's \`fuzz-crashes-<shard>\` artifacts; the summary of each shard that failed:"
	for s in $summaries; do
		echo
		echo '```'
		cat "$s"
		echo '```'
	done
	echo
	echo "Triage (security/audit-2026-12/fuzzing.md §2.4): replay the input with the \`go test -run\` line above, write the finding up, fix it, and commit the minimized input under \`<pkg>/testdata/fuzz/<Fuzz>/\` with the fix, so it is a regression seed from then on. A gap that stays open goes on the skip list in scripts/fuzz.sh with its issue number. Close this issue by hand when the inputs above are committed seeds; the next crash opens a new one."
	echo
	echo "Opened by .github/workflows/nightly.yml (fuzz-report)."
} >"$tmp"

if [ "${FUZZ_ISSUE_DRY:-}" != "" ]; then
	cat "$tmp"
	exit 0
fi
echo "::warning::$title: ${RUN_URL:-}"
n=$(gh issue list --state open --label security --search "\"$title\" in:title" --json number --jq '.[0].number')
if [ -n "$n" ]; then
	gh issue comment "$n" --body-file "$tmp" >/dev/null
	echo "fuzz-issue: commented on issue #$n"
else
	gh issue create --title "$title" --label security --body-file "$tmp"
fi
