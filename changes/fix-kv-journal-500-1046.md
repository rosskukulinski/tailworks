---
kind: fix
upgrade: []
---
A KV namespace can no longer be broken through the store journal API
(issue #1046). `POST .../stores/kv/{name}/journal` (and the `append`
phase of a journal rebuild) used to accept any bytes as an entry, and
every later read of that namespace (`tw kv key get`, the KV admin API)
answered `500 internal` because the entry is not a KV entry. mgmt now
decodes each entry of a `kv` append first and refuses the whole batch
with `400 bad_request` naming the first bad entry (`entries[2]: kvwire:
…`); nothing is appended. Workers' own KV writes and `tw kv key put` already
write KV entries and are unaffected; `r2` and `d1` stores are unchanged.
