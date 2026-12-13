#!/bin/sh
# check-secrets-test.sh: scripts/check-secrets.sh flags every credential
# shape it knows (one fixture per shape, each an obviously fake value),
# still flags a real home directory and private-workflow notes, passes the
# documented placeholders (clean.md), and reports file:line without echoing
# the match; scripts/pre-commit refuses the same credential shapes when
# staged and lets clean.md through. The fixtures live in
# scripts/testdata/check-secrets/, except the Tailscale key, which is
# assembled here at run time: the pre-commit hook refuses to commit that
# shape wherever it is, which is the point of the hook. Each fixture is
# copied into a throwaway git repo as its only (staged) file and both
# scripts run there; on this repo the fixture directory is excluded from
# both (issue #889). Run: sh scripts/check-secrets-test.sh
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
FIX=$ROOT/scripts/testdata/check-secrets
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }

# The one fixture that can't be a tracked file (see above). Its shape:
# tskey-<kind>-<8+ alnum>-<20+ alnum>, in the self-describing fake words.
GEN=$T/gen
mkdir -p "$GEN"
printf 'tskey-%s-%s-%s\n' auth fixture00 fixturefixturefixture00 >"$GEN/tskey.txt"
echo 'check-secrets fixture: not a real Tailscale key (the shape only)' >>"$GEN/tskey.txt"

check() { # path: run check-secrets.sh on a repo whose only (staged) file is the fixture; output in $T/out
	rm -rf "$T/repo"
	git init -q "$T/repo" 2>/dev/null
	cp "$1" "$T/repo/$(basename "$1")"
	git -C "$T/repo" add "$(basename "$1")"
	(cd "$T/repo" && sh "$ROOT/scripts/check-secrets.sh") >"$T/out" 2>&1
}
hook() { # run scripts/pre-commit on the same staged fixture; output in $T/hook
	(cd "$T/repo" && sh "$ROOT/scripts/pre-commit") >"$T/hook" 2>&1
}
flagged() { # path what: the check fails, names the shape and the line, and doesn't echo the match; the hook refuses
	b=$(basename "$1")
	if check "$1"; then fail "$b passed check-secrets"; fi
	grep -qF "check-secrets: a tracked file contains $2:" "$T/out" || fail "$b: expected '$2', got: $(cat "$T/out")"
	grep -qF "$b:1" "$T/out" || fail "$b: file:line not reported: $(cat "$T/out")"
	if grep -qF -e "$(head -1 "$1")" "$T/out"; then fail "$b: the match was echoed: $(cat "$T/out")"; fi
	if hook; then fail "pre-commit let $b through"; fi
	grep -q '^pre-commit: refusing to commit' "$T/hook" || fail "$b: pre-commit output: $(cat "$T/hook")"
}

n=0
for f in "$GEN"/* "$FIX"/*; do
	b=$(basename "$f")
	case $b in
	tskey.txt) flagged "$f" 'a Tailscale key' ;;
	private-key.pem) flagged "$f" 'a private key (PEM header)' ;;
	github-token-*.txt) flagged "$f" 'a GitHub token' ;;
	aws-access-key.txt) flagged "$f" 'an AWS access key ID' ;;
	npm-token.txt) flagged "$f" 'an npm token' ;;
	slack-token.txt) flagged "$f" 'a Slack token' ;;
	home-dir.md)
		if check "$f"; then fail "$b passed check-secrets"; fi
		grep -q 'names a real home directory' "$T/out" || fail "$b: $(cat "$T/out")"
		;;
	private-notes.md)
		if check "$f"; then fail "$b passed check-secrets"; fi
		grep -q 'private-workflow notes' "$T/out" || fail "$b: $(cat "$T/out")"
		;;
	clean.md)
		check "$f" || fail "clean.md (the documented placeholders) was flagged: $(cat "$T/out")"
		grep -qx 'check-secrets: ok' "$T/out" || fail "clean.md: $(cat "$T/out")"
		hook || fail "pre-commit refused clean.md: $(cat "$T/hook")"
		;;
	*) fail "no expectation for fixture $b (add one to scripts/check-secrets-test.sh)" ;;
	esac
	n=$((n + 1))
done
[ "$n" -ge 11 ] || fail "only $n fixtures"
echo "check-secrets-test: ok ($n fixtures)"
