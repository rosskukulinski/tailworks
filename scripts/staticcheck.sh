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
# …). The tags, and the packages that have such files, come from
# scripts/buildtags.sh, so a new tag needs no list. Only those packages are
# checked, with all the tags set at once: one more run, not one per tag.
# That needs the tagged files to build together, which they do while no two
# tags choose between two versions of the same code. A file behind a
# negated tag (!twtestpanic) is checked by the first pass. (scripts/vet.sh
# vets each package's sets of tags separately.)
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

# The tagged pass: every tag and every package scripts/buildtags.sh lists.
GO=$GO sh "$(dirname "$0")/buildtags.sh" >"$tmp/sets"
if [ -s "$tmp/sets" ]; then
	tags=$(cut -d' ' -f2 "$tmp/sets" | tr , '\n' | sort -u | paste -sd, -)
	pkgs=$(cut -d' ' -f1 "$tmp/sets" | sort -u)
	for os in linux darwin; do
		GOOS=$os CGO_ENABLED=0 $GO list -e -tags "$tags" -f '{{if or .GoFiles .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' $pkgs |
			grep -v '/cmd/tw-vz$' | sort >"$tmp/$os"
	done
	check "$tags"
fi
exit $status
