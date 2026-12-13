#!/bin/sh
# The build tags the //go:build lines use, and the packages that use them,
# for scripts/staticcheck.sh and scripts/vet.sh (make lint).
#
# usage: scripts/buildtags.sh
#
# Prints "<package> <tags>" (tags comma-separated and sorted) for each
# package that has a file behind a build tag, once per set of tags its
# files ask for: e2e/multimgmt builds with e2emultimgmt, and with
# e2emultimgmt and e2ereal for svc_real_test.go. A file asks for the names
# its constraint doesn't negate ("e2ereal && !linux" asks for e2ereal; one
# that only negates, "!twtestpanic", builds without tags). A tag is any
# name other than a GOOS, a GOARCH or one of Go's own (unix, cgo, gc,
# gccgo, ignore, go1.N, goexperiment.*), so a new tag needs no list. The
# files are those `git ls-files -co --exclude-standard` lists, like make
# lint's gofmt check, without those go doesn't build as this module's
# (testdata, _x and .x directories, other modules such as tools/).
set -eu
GO=${GO:-go}
mod=$($GO list -m)
gotags=$({ $GO tool dist list | tr / '\n'; echo unix cgo gc gccgo ignore; } | sort -u | tr '\n' ' ')
files=$(git ls-files -co --exclude-standard '*.go')
modules=$(git ls-files '*/go.mod' | sed 's,go\.mod$,,' | tr '\n' ' ')

# "<package> <file> <tag>" for each tag a file asks for: a name under an
# even number of negations ("!a" and "!(a || b)" negate a).
printf '%s\n' "$files" | xargs grep -H '^//go:build' |
	awk -F'//go:build' -v mod="$mod" -v gotags="$gotags" -v modules="$modules" '
	BEGIN {
		n = split(gotags, t, " ")
		for (i = 1; i <= n; i++)
			skip[t[i]] = 1
		nm = split(modules, other, " ")
	}
	{
		file = $1
		sub(/:$/, "", file)
		if (file ~ /(^|\/)(testdata|[._][^\/]*)\//)
			next
		for (i = 1; i <= nm; i++)
			if (index(file, other[i]) == 1)
				next
		dir = file
		pkg = sub(/\/[^\/]*$/, "", dir) ? mod "/" dir : mod
		e = $2
		gsub(/[()!]/, " & ", e)
		n = split(e, t, "[ \t]+")
		d = 0
		neg[0] = 0
		bang = 0
		for (i = 1; i <= n; i++) {
			x = t[i]
			if (x == "" || x == "&&" || x == "||")
				continue
			if (x == "!") {
				bang = !bang
			} else if (x == "(") {
				d++
				neg[d] = (neg[d-1] + bang) % 2
				bang = 0
			} else if (x == ")") {
				d--
			} else {
				if ((neg[d] + bang) % 2 == 0 && !(x in skip) && x !~ /^go(1\.[0-9]+$|experiment\.)/)
					print pkg, file, x
				bang = 0
			}
		}
	}' |
	sort -u |
	awk '{
		if ($1 " " $2 != key) {
			if (key != "")
				print out
			key = $1 " " $2
			out = $1 " " $3
		} else {
			out = out "," $3
		}
	}
	END { if (key != "") print out }' |
	sort -u
