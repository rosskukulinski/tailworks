---
kind: fix
upgrade: []
---
`_redirects` and `_headers` files are now refused when a path, destination
or header value holds a control character (below 0x20, or 0x7f; a tab
between fields is still fine) or invalid UTF-8. The error names the line,
for example `_headers:3: "/\xc4": invalid UTF-8`. Before, such a rule was
accepted and then failed at request time: the router's Headers API refuses
a control character (so the rule's path returned a 500), and invalid UTF-8
turned into U+FFFD, so the rule matched a different path than the file
named (issue #926).
