#!/bin/sh
# compat-tables-pr.sh <compat-dev-*.json>: what nightly.yml's compat-tables
# job runs after `make e2e-compat-dev` (issue #325). It regenerates the
# upstream-examples tables of docs/COMPAT.md and e2e/compat/upstream-results.json
# from the night's results (`make compat-upstream DEV=<file>`) and, when they
# change, opens or updates the one bot PR from branch bot/compat-tables. It
# never pushes to master.
#
# "Change" means a result changed (an outcome, a pinned source, a probe's
# step count, an example added or dropped), not only the run's date, commit
# and platform. When only those moved, the PR is still updated if one is open
# (so it carries the newest run), or opened when the committed run is older
# than COMPAT_TABLES_MAX_AGE_DAYS (default 7), so the date in COMPAT.md
# doesn't go stale.
#
# A run with an unexpected outcome (FAIL, XPASS) isn't publishable
# (compatreport refuses it): the script says so and exits 0; the suite job's
# failure and the "nightly suites failing" issue are the signal.
#
# Env: GH_TOKEN, GH_REPO (gh), RUN_URL (into the PR body), COMPAT_PR_TOKEN_SET
# ("true" when GH_TOKEN is the COMPAT_PR_TOKEN secret, whose pushes start CI;
# else the body says CI must be started by hand). DRY_RUN=1: print what it
# would push and the PR body; push nothing.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
export GOTOOLCHAIN=local

res=${1:?usage: compat-tables-pr.sh <compat-dev-*.json>}
branch=bot/compat-tables
results=e2e/compat/upstream-results.json
max_age=${COMPAT_TABLES_MAX_AGE_DAYS:-7}

if ! go run ./e2e/compat/compatreport -dev "$res" 2>"${TMPDIR:-/tmp}/compatreport.err"; then
	if grep -q "classify it" "${TMPDIR:-/tmp}/compatreport.err"; then
		echo "compat-tables: tonight's run has an unexpected outcome, so it isn't published:"
		cat "${TMPDIR:-/tmp}/compatreport.err"
		exit 0
	fi
	cat "${TMPDIR:-/tmp}/compatreport.err" >&2
	exit 1
fi
if git diff --quiet -- docs/COMPAT.md "$results"; then
	echo "compat-tables: the tables are unchanged"
	exit 0
fi

norm='del(.dev.date, .dev.commit, .dev.platform)'
changed=1
if git show "HEAD:$results" | jq -S "$norm" >"${TMPDIR:-/tmp}/old.json" &&
	jq -S "$norm" "$results" >"${TMPDIR:-/tmp}/new.json" &&
	cmp -s "${TMPDIR:-/tmp}/old.json" "${TMPDIR:-/tmp}/new.json"; then
	changed=0
fi

open=""
if [ "${DRY_RUN:-}" != 1 ]; then
	open=$(gh pr list --head "$branch" --state open --json number --jq '.[0].number // empty')
fi
if [ "$changed" = 0 ] && [ -z "$open" ]; then
	last=$(git show "HEAD:$results" | jq -r '.dev.date // empty')
	then=$(date -u -d "$last" +%s 2>/dev/null || date -u -j -f %Y-%m-%d "$last" +%s 2>/dev/null || echo 0)
	age=$(( ($(date -u +%s) - then) / 86400 ))
	if [ -n "$last" ] && [ "$age" -lt "$max_age" ]; then
		echo "compat-tables: only the run date moved, and the committed run ($last) is $age days old: no PR"
		exit 0
	fi
fi

date=$(jq -r '.dev.date' "$results")
title="compat: upstream-examples tables from the nightly of $date"
summary="Only the run's date, commit and platform changed: every recorded result is the same."
if [ "$changed" = 1 ]; then
	summary="A recorded result changed. The diff of \`$results\` has the outcomes; the tables in \`docs/COMPAT.md\` are rendered from it."
fi
ci_note=""
if [ "${COMPAT_PR_TOKEN_SET:-}" != true ]; then
	ci_note="
**CI doesn't start on its own for this PR.** It was pushed with the workflow's \`GITHUB_TOKEN\` (no \`COMPAT_PR_TOKEN\` secret is set), and GitHub starts no workflow for that token's pushes. To run CI, close and reopen this PR, or run \`gh workflow run ci.yml --ref $branch\`.
"
fi
body="The nightly's \`make e2e-compat-dev\` run, published with \`make compat-upstream\` (\`scripts/compat-tables-pr.sh\`, issue #325).

$summary

- Run: ${RUN_URL:-(local)}
- Branch \`$branch\` is rebuilt from master each night the tables change; this PR is updated in place, never a new one. Merging it is the only way these files reach master.
$ci_note"

git add docs/COMPAT.md "$results"
if [ "${DRY_RUN:-}" = 1 ]; then
	echo "compat-tables (dry run): would push $branch and open or update a PR"
	echo "title: $title"
	printf '%s\n' "$body"
	git diff --cached --stat
	exit 0
fi
git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
	commit -q -m "$title" -m "From $RUN_URL (scripts/compat-tables-pr.sh)."
git push --force origin "HEAD:refs/heads/$branch"
if [ -n "$open" ]; then
	gh pr edit "$open" --title "$title" --body "$body"
	echo "compat-tables: updated PR #$open"
else
	gh pr create --base master --head "$branch" --title "$title" --body "$body"
fi
