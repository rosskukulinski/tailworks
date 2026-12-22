---
kind: fix
upgrade: [workerd]
---
The pinned workerd moves from 1.20261208.1 to 1.20261217.1, which carries
V8 16.0.141.12 (Chrome 160).

Workerd changes apps may notice:

- Durable Object alarms: `sync()` waits for an alarm that was moved later to be
  scheduled, and an abandoned alarm waits for pending commits.
- Hibernatable WebSockets drain their queued sends and closes after
  hibernating. A clean closing handshake no longer reports a spurious error.
- A JS RPC method that throws no longer triggers a spurious hang abort.
- `node:*` compatibility fixes, including `crypto.randomUUIDv7()`,
  `stream/consumers` `bytes()`, and a `URLPattern` export from `node:url`.

`enable_abortsignal_rpc` is no longer experimental, and becomes the default
on compatibility dates from 2027-01-12. `import_defer` and `udp_egress` are
new experimental flags. tailworks refuses them like the other experimental
flags, so a Worker still can't send UDP. The Pyodide bundles are unchanged.
Apps don't need changes.

`workerd --version` now prints the V8 version on a second line. `tw doctor`
shows both on one line.

Operator action: workerd moves to 1.20261217.1.
