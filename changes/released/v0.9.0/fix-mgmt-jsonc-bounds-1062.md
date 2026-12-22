---
kind: security
upgrade: []
---
mgmt reads a deploy bundle's `tailworks.jsonc` and `wrangler.jsonc` with
the same bounded reader as hosts, so a config over 1 MiB, or with more than
100000 `[` and `{` characters, is refused with `400 bad_bundle` naming the
file and the limit, before it is parsed (issue #1062). Before, mgmt parsed
these files without a bound: a `tailworks.jsonc` of a million nested `[`
overflowed the stack and killed the mgmt process at `tw deploy` (or a dry
run), and a large flat config made it allocate about 200 times the file's
size. Anyone allowed to deploy to a tenant could do this. Hosts refuse such
configs since v0.9.0, so this refuses nothing a current host would run.
