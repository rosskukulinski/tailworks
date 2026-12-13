---
kind: fix
upgrade: []
---
`tw kv put` and the KV admin API now refuse metadata that is not UTF-8
("metadata must be UTF-8"). Before, metadata that was valid JSON but held
invalid bytes was accepted and stored with those bytes replaced by U+FFFD,
so what was stored was not what was checked. JSON written by Worker code
is always UTF-8, so nothing a Worker writes changes.

A node certificate (the per-object certificate mgmt signs at `ready`) now
has exactly one wire form: a text that decodes to the same bytes only
because of non-zero base64 padding bits or ignored line breaks is refused
as malformed. Every certificate mgmt has issued is unchanged and still
verifies.
