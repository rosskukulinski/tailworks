---
kind: fix
upgrade: []
---
An image reference whose registry is not a host name, an IP address or a
bracketed IPv6 literal, with an optional port (for example `a b.c/x`,
`.com/x`, `a_b-c.d/x` or `ghcr.io#evil/x`), is now refused with
`image reference "…": bad registry host "…"`. Before, such a reference
parsed and its registry string was used as the origin of the registry's
URLs. A `containers` image in `tailworks.jsonc` or a `tw images` argument
that relied on one is now an error; ordinary references (`debian:12`,
`ghcr.io/a/b:v1`, `localhost:5000/x`, `127.0.0.1:5000/x`, `[::1]:5000/x`,
`tw.local/…`) are unchanged.

The R2 object listing (`tw r2 object ls`) and the fs sweep now read a
bucket's index journal with one decoder, so an index entry that one of
them refused and the other accepted is now refused by both, and an entry
from a newer tailworks is reported as version skew by both.
