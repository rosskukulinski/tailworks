---
kind: feature
upgrade: [protocol, feature-string]
---
A workload's node is now named after the workload: `tw-<workload>` (with
the tenant's name prefix, and your `--hostname-prefix` in place of `tw-`),
instead of `tw-<workload>-<id>`. Other apps on the tailnet can call it as
`http://tw-<workload>/`, and the name stays across redeploys, `tw undeploy`
and deploy, and `tw down --purge`. Object nodes keep their ID-based names.
A workload that declares `"public"` routes keeps the old name, since its
public node already uses the workload's name for the public URL, and so
does a workload named like tailworks' own nodes (`mgmt`, `host…`).

Existing workload nodes are renamed in place at their next deploy, once
their host runs this release (hosts advertise the `workload-node-name`
feature). Anything that called a workload by its old
`tw-<workload>-<id>` name must switch to `tw-<workload>`; `tw ls` shows
the new name.

Operator action: upgrade the hosts, then redeploy a workload to move it to
its new name.
