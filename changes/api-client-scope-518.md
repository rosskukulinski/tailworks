---
kind: fix
upgrade: [protocol]
---
Contributor-only change: the generated Go client in `hostd/mgmtapi/v1` now
covers only the 32 `/v1` operations tw-hostd and `tw logs` call, so it is
about 16,600 lines instead of 44,100. The wire contract is unchanged; only
the description text in `api/openapi.yaml` moved, so this has no effect on
upgrades, auth, audit or policy.
