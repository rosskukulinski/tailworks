---
kind: feature
upgrade: [config-default]
---
`tw audit` hides plumbing records by default: keys, credentials and
configuration released to a host (`credential`, `secret_release`,
`telemetry_release`, `volume_key`, `obo_root`, `remint`, `revoke`), pool
and container bookkeeping (`transfer`, `container_reserve`,
`container_release`, `image_pin`) and upgrade and purge steps
(`upgrade_step`, `release_artifact`, `tenant_purge_host`). The footer says
how many it hid, by kind; `-n` counts only the records shown. `--all`
(alone, or with an object, `--human` or `--trace`) or the new
`--kind <kind>` shows them. `tw audit --json` is unchanged and has every
record, as do `GET /v1/audit` and the audit log itself. The admin
console's audit page hides the same kinds without an event filter and
links to the page with them. `tw audit --trace <id> --all` now lists the
trace (it listed the whole tenant).
