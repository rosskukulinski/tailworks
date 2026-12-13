---
kind: security
upgrade: []
---
A `public.routes` pattern in `tailworks.jsonc` is now refused when it holds
a control character (a byte below 0x20, or 0x7f); `tw deploy`, tw-mgmt's
deploy gate and tw-hostd's bundle parser all share the check. Before, such a
pattern was accepted and `tw deploy` printed it raw, so a route like
`"/a\u001b[2J"` could clear or recolour the terminal of whoever deployed or
inspected the app. The public URL and routes on `tw deploy`'s public line,
`tw expose names`, `tw image public add|ls`, `tw telemetry show` and the
approvers note of `tw policy` now print every control, bidi and C1
character escaped, as `tw ls`, `tw audit` and `tw status` already did
(issue #887).
