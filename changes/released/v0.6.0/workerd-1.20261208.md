---
kind: security
upgrade: [workerd]
---
The pinned workerd moves from 1.20261121.1 to 1.20261208.1, which carries
V8 15.9.128.39 (Chrome 159). The old pin's V8 15.8 was a milestone behind
Chrome stable (159.0.8154.58, 2026-12-08), so this picks up the V8 security
fixes Chrome 159 shipped (#702).

Other workerd changes apps may notice: WebSocket `send()` throws
`InvalidStateError` while connecting and sends a `Blob` as a binary message
(cloudflare/workerd#8845, #8850); `node:http`'s `statusMessage` defaults to
the status code's reason phrase (#8764); `console.count()` and
`console.time()` convert labels to strings (#8843); SubtleCrypto rejects
`SharedArrayBuffer`-backed views (#8775); `node:util` gains
`MIMEType.parse()` (#8108). `rpc_dispose_cancels_call` is no longer
experimental, and `internal_new_http_client` is a new experimental flag that
tailworks refuses like the others. Apps don't need changes.

On Linux, the process-tier sandbox now lets workerd read
`/sys/devices/system/node`: workerd's allocator reads the NUMA topology at
startup since cloudflare/workerd#8650 and aborts when Landlock refuses it.

Python Workers on the current compatibility dates now load Pyodide bundle
`pyodide_314.0.6_2026-08-17_13` (was `_12`). Hosts fetch it on first use,
and the microVM guest image carries it.

Operator action: workerd moves to 1.20261208.1.
