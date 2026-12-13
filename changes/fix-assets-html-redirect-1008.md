---
kind: fix
upgrade: []
---
Static assets: the `html_handling` redirects (`.html` stripped, a trailing
slash added or dropped, `index.html` collapsed) now keep the path
percent-encoded, as Cloudflare's asset worker does (issue #1008). Before,
the `Location` carried the decoded file name, so a file whose name holds
`%`, `?`, `#` or a non-ASCII character redirected to a URL that did not
come back to it (`/100%25.html` went to `/100%`, `/q%3F.html` to `/q?`).
Now `/100%25.html` redirects to `/100%25` and `/%E6%97%A5/index.html` to
`/%E6%97%A5/`, with the request's query kept. `_redirects` destinations
are unchanged.
