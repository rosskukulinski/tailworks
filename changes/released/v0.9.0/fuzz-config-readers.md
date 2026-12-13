---
kind: fix
upgrade: []
---
`tw audit` and the console's audit page no longer show `%!s(<nil>)` for a
`create` record whose `namespace` or `name` is missing or not a string;
the field prints as it is.

A wrangler `services` binding name is capped at 128 characters at deploy,
the length the API that resolves a binding already requires; a longer name
was accepted and could never be called.

`tw d1 migrations apply` no longer sends an empty statement to D1 for a
chunk of a migration file that holds only comments and a form feed or
another non-ASCII space between them; such a chunk is dropped like one
with ordinary whitespace.
