---
kind: fix
upgrade: [cli-json, protocol]
---
A KV namespace's listing no longer depends on every journal entry being a
KV entry a reader can name (issue #998). An entry whose key or metadata
KV's rules refuse (an empty key, `.`, `..`, a key over 512 bytes, metadata
that is not JSON), which only a writer bypassing the KV module could have
appended, used to be listed by `tw kv key ls` and the KV admin API as a key
that `get` and `delete` then refused, and metadata that is not JSON failed
the whole listing. Such entries are now left out and counted: `tw kv key
ls` ends with `n unreadable entries left out`, and `GET
…/stores/kv/{name}/keys` and `tw kv key ls --json` have `unreadable`
(absent when there are none). hostd refuses such an entry at its host API
(`POST /v1/store/append`, kind `kv`) with `400 bad_request` naming the
entry, and mgmt's journal API refuses it the same way (it has refused
entries that are not KV entries at all since issue #1046).
