---
kind: feature
upgrade: [config-default]
---
A workload with `"replicas"` > 1 now gets the Tailscale Service
`svc:<workload>` by default when its `tailworks.jsonc` has no
`tailnet.service`: a Service is how several replicas share one name and
address. `"tailnet": { "service": false }` opts out; `true` or a name work
as before. `tw deploy` marks the Service line "(default for replicas > 1;
`tailnet.service: false` turns it off)", and when the Services scope or
the `autoApprovers.services` entry is missing, the deploy fails as it does
for an explicit Service, with `"service": false` added to the fix. On
Headscale the default doesn't apply. Single-instance workloads are
unchanged.

The `mcp` template now hosts a Service (`"service": true`), so other apps
call it at a stable `http://<app>/`; its policy comment grants the app cap
on `svc:<app>`. On a Headscale `tw`, `tw init --template mcp` leaves the
line out. The `ai-agent` template's grant stays on `tag:tw-wl-mcp`: its
service binding dials the workload node.

Operator action: existing workloads with `replicas` > 1 and no
`tailnet.service` get a Service at their next deploy. They need an OAuth
client with Services › Write and the `autoApprovers.services` entry
(`tw policy --apply` writes it), or `"tailnet": { "service": false }`.
