---
kind: fix
upgrade: [config-default]
---
The README quick start is now three steps: install, `tw up` (which
prints the one policy line to paste and the OAuth client to create), and
`tw init hello && cd hello && tw deploy`. Every next-step hint agrees with
it: `install.sh` ends with `Next: tw doctor   then   tw up`; `tw up`,
`tw link` and the `not_up` error suggest `tw init hello && cd hello && tw
deploy` and plain `tw up`; `tw init` and `npm create tailworks` print `cd
<dir> && tw deploy` (it asks before writing the policy lines, so
`--apply-policy` is no longer needed on a terminal), then `tw dev` to try
it first. The whole policy snippet for pasting by hand moved to
docs/INSTALL.md.
