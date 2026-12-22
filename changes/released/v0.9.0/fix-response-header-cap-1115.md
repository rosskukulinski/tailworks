---
kind: security
upgrade: []
---
hostd now reads at most 1 MiB of the response headers in an app's answer,
the status line included (issue #1115). The cap covers a Worker's,
Durable Object's, microVM's or Node app's answer to its caller, and a
container's answer to `ctx.container.getTcpPort(port).fetch()`. Before, it
read up to 10 MiB for every request in flight, so one tenant could make the
hostd that serves every tenant on the host hold that much memory per
request it kept open. An answer over the cap is not passed on: the caller
gets `503 upstream_unavailable`, and its detail names the cap. For a
container, that replaces `not_listening`, because the container did
answer. The cap is listed in `docs/limits.md`.

Operator action: none.
