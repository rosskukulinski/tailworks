---
kind: security
upgrade: []
---
A `_redirects` rule whose path destination starts with a placeholder (for
example `/docs/* /:splat 302`) could redirect off-site: a request with an
empty segment, such as `/docs//evil.example/x`, got `Location:
//evil.example/x`, a protocol-relative URL. The asset router now collapses
runs of `/` and `\` in a path destination's path part after filling in the
placeholders, as Cloudflare does, so that request redirects to
`/evil.example/x`. External (`https://`) destinations are unchanged.
