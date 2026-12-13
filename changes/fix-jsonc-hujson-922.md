---
kind: fix
upgrade: []
---
Hosts read `wrangler.jsonc` and `tailworks.jsonc` with the same JSONC parser
as `tw` and mgmt (hujson), so a config means one thing everywhere (issue
#922). Parsing is slightly stricter than before: a leading comma (`[,]`,
`{,}`) and a `//` comment on the last line without a newline after it,
which hosts used to accept silently, are refused, and the error names the
file, line and column (`wrangler.jsonc: hujson: line 4, column 1: parsing
comment: unexpected EOF (a // comment on the last line needs a newline
after it)`). `tw deploy` already refused such a config at mgmt, so no
deployed app changes. A config file over 1 MiB, or with more than 100000
`[` and `{` characters, is refused before it is parsed.
