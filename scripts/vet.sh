#!/bin/sh
# go vet for linux and darwin: every package, and the files behind a build
# tag with their tags. Run by `make vet` (part of make lint).
#
# usage: scripts/vet.sh
#
# Both OSes on any host, as in scripts/staticcheck.sh, so a Mac vets the
# linux-only code (hostd/vm/helper, guest/…) and CI the darwin-only code.
# The host's OS builds with cgo, as a plain `go vet` does. The other one is
# a cross build, without cgo, so cmd/tw-vz (Virtualization.framework, which
# needs cgo) is left out of it.
#
# The tagged files: for each package that has some, scripts/buildtags.sh
# lists the sets of tags they ask for, and each set is vetted. e2e/multimgmt
# is vetted with e2emultimgmt (make e2e-multimgmt) and with e2emultimgmt
# and e2ereal (make e2e-mm-svc), so a file that only compiles with another
# set's files fails here. One go vet run takes the sets of several packages
# when its tags give each of those packages exactly that set of its own
# tags. The largest sets go first, so most packages land in the first run.
# A run's other tags reach a package's imports too (twtestpanic builds
# hostd's test hook), which is harmless while a tag only adds code.
set -eu
GO=${GO:-go}
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
status=0

# The runs: a "<tags> <package>…" line each.
GO=$GO sh "$(dirname "$0")/buildtags.sh" >"$tmp/sets"
awk '{ print split($2, t, ","), $1, $2 }' "$tmp/sets" | sort -k1,1nr -k2,2 -k3,3 |
	awk '
	function has(set, x) { return index("," set ",", "," x ",") > 0 }
	# fits(c, r): set c can join run r if, with c in it, the run still
	# gives each of its packages exactly that package set of tags.
	function fits(c, r,    t, n, k, m, mm, j) {
		n = split(tags[r] "," cfg[c], t, ",")
		for (k = 1; k <= n; k++)
			if (t[k] != "" && has(all[pkg[c]], t[k]) && !has(cfg[c], t[k]))
				return 0
		m = split(members[r], mm, " ")
		n = split(cfg[c], t, ",")
		for (j = 1; j <= m; j++)
			for (k = 1; k <= n; k++)
				if (has(all[pkg[mm[j]]], t[k]) && !has(cfg[mm[j]], t[k]))
					return 0
		return 1
	}
	{
		pkg[NR] = $2
		cfg[NR] = $3
		all[$2] = all[$2] "," $3
	}
	END {
		runs = 0
		for (c = 1; c <= NR; c++) {
			for (r = 1; r <= runs; r++)
				if (fits(c, r))
					break
			if (r > runs)
				runs = r
			tags[r] = tags[r] "," cfg[c]
			members[r] = members[r] " " c
		}
		for (r = 1; r <= runs; r++) {
			n = split(tags[r], t, ",")
			line = ""
			for (k = 1; k <= n; k++)
				if (t[k] != "" && !has(line, t[k]))
					line = line (line == "" ? "" : ",") t[k]
			m = split(members[r], mm, " ")
			for (j = 1; j <= m; j++)
				line = line " " pkg[mm[j]]
			print line
		}
	}' >"$tmp/runs"

# vet <os> <tags> <packages>: go vet them for that OS, those that have
# files there.
vet() {
	os=$1 tags=$2
	shift 2
	GOOS=$os $GO list -e -tags "$tags" -f '{{if or .GoFiles .CgoFiles .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' "$@" >"$tmp/list"
	grep -v "$skip" "$tmp/list" >"$tmp/pkgs" || true
	if [ -s "$tmp/pkgs" ] && ! GOOS=$os $GO vet -tags "$tags" $(cat "$tmp/pkgs"); then
		echo "scripts/vet.sh: that was GOOS=$os go vet -tags '$tags'" >&2
		status=1
	fi
}

for os in linux darwin; do
	skip='^$'
	[ "$(GOOS=$os $GO env CGO_ENABLED)" = 1 ] || skip='/cmd/tw-vz$'
	vet $os '' ./...
	while read -r tags pkgs <&3; do
		vet $os "$tags" $pkgs
	done 3<"$tmp/runs"
done
exit $status
