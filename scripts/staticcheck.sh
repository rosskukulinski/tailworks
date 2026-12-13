#!/bin/sh
# staticcheck for linux and darwin, run by `make staticcheck`.
#
# usage: scripts/staticcheck.sh <path to staticcheck>
#
# Packages that build on both OSes are checked together with -matrix, so
# code that only one OS uses isn't reported unused. Packages that build on
# one OS only (hostd/vm/helper, …) are checked for that OS alone: -matrix
# fails on a package that has no files for one of its configurations.
# Everything is type-checked with cgo off, so a Mac and CI see the same
# thing. cmd/tw-vz (cgo, Virtualization.framework) can't be type-checked
# without cgo, so it's left out.
#
# A second pass checks the files behind a build tag, which the first never
# sees: the e2e suites' (e2emultimgmt, …) and the test hooks' (twtestpanic,
# …). Its tags are every name in a //go:build line that isn't a GOOS, a
# GOARCH or one of Go's own (unix, cgo, go1.N, …), so a new tag needs no
# list. It checks only the packages that have a tagged file, with all the
# tags set at once: one more run, not one per tag. That needs the tagged
# files to build together, which they do while no two tags choose between
# two versions of the same code. A file behind a negated tag (!twtestpanic)
# is checked by the first pass.
set -eu
sc=$1
GO=${GO:-go}
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
status=0

# check [tags]: staticcheck the packages in $tmp/linux and $tmp/darwin (the
# import paths that build for each OS, sorted), with those build tags. The
# -matrix run marks a finding with tags [darwin_tags,linux_tags].
check() {
	flags=${1:+-tags=$1}
	name=${1:+_tags}
	both=$(comm -12 "$tmp/linux" "$tmp/darwin")
	linux_only=$(comm -23 "$tmp/linux" "$tmp/darwin")
	darwin_only=$(comm -13 "$tmp/linux" "$tmp/darwin")
	if [ -n "$both" ]; then
		printf 'linux%s: GOOS=linux CGO_ENABLED=0 %s\ndarwin%s: GOOS=darwin CGO_ENABLED=0 %s\n' "$name" "$flags" "$name" "$flags" |
			"$sc" -matrix $both || status=1
	fi
	if [ -n "$linux_only" ]; then
		GOOS=linux CGO_ENABLED=0 "$sc" $flags $linux_only || status=1
	fi
	if [ -n "$darwin_only" ]; then
		GOOS=darwin CGO_ENABLED=0 "$sc" $flags $darwin_only || status=1
	fi
}

for os in linux darwin; do
	GOOS=$os CGO_ENABLED=0 $GO list ./... | grep -v '/cmd/tw-vz$' | sort >"$tmp/$os"
done
check

# The tagged pass. One "<package> <tag>" line per tag a //go:build names.
mod=$($GO list -m)
gotags=$({ $GO tool dist list | tr / '\n'; echo unix cgo gc gccgo ignore; } | sort -u | tr '\n' ' ')
git ls-files -co --exclude-standard '*.go' | xargs grep -H '^//go:build' |
	awk -F'//go:build' -v mod="$mod" -v gotags="$gotags" '
	BEGIN { n = split(gotags, t, " "); for (i = 1; i <= n; i++) skip[t[i]] = 1 }
	{
		dir = $1
		pkg = sub(/\/[^\/]*:$/, "", dir) ? mod "/" dir : mod
		n = split($2, t, "[^A-Za-z0-9_.]+")
		for (i = 1; i <= n; i++)
			if (t[i] != "" && !(t[i] in skip) && t[i] !~ /^go(1\.[0-9]+$|experiment\.)/)
				print pkg, t[i]
	}' >"$tmp/tagged"
if [ -s "$tmp/tagged" ]; then
	tags=$(cut -d' ' -f2 "$tmp/tagged" | sort -u | paste -sd, -)
	cut -d' ' -f1 "$tmp/tagged" | sort -u >"$tmp/pkgs"
	for os in linux darwin; do
		GOOS=$os CGO_ENABLED=0 $GO list -tags "$tags" ./... >"$tmp/all"
		grep -Fx -f "$tmp/pkgs" "$tmp/all" | grep -v '/cmd/tw-vz$' | sort >"$tmp/$os"
	done
	check "$tags"
fi
exit $status
