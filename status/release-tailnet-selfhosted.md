Last update: 2026-12-12 PT. release.yml's `tailnet` job moves to the self-hosted release runner (#831).

## What changed

- `.github/workflows/release.yml`: `tailnet` runs on
  `[self-hosted, macOS, ARM64, tw-release]`, like `mac-cli`, so the shared
  ACME cache (`~/.cache/tailworks-e2e/acme`, #795) persists and
  `TestRealServiceHTTPS` reuses its `ttest-tssvc` certificate instead of
  asking Let's Encrypt for a new one each run (5 per name per week).
- macOS runners have no `services:` containers, so e2e-mm-svc's Postgres is
  now a per-run Docker container (`tw-release-pg-<run>-<attempt>`) on a free
  loopback port; the DSN goes to `$GITHUB_ENV`; the container is removed in
  the `always()` cleanup step. setup-go has `cache: false`, as on the other
  self-hosted jobs.
- `docs/RELEASING.md` "Release runner": the `tailnet` job, why the ACME
  directory must be kept, Docker for Postgres, six self-hosted jobs.

## Checked

- The seven suites (`e2e-real`, `e2e-oauth`, `e2e-public`, `e2e-svc`,
  `e2e-svc-caps`, `e2e-mm-svc`, `e2e-coldid-real`) have no Linux-only code
  paths unless `TW_E2E_TIER=microvm`, which the job doesn't set.
- The Postgres step, run locally against Docker: container ready, DSN
  written with the mapped port.
- The workflow parses as YAML; actionlint wasn't available locally.
- No release or rehearsal run was triggered (each one issues certificates).

## Trade-off

The process tier's real-tailnet suites now run on macOS instead of Linux
amd64. Linux over a real tailnet is still covered by `linux-amd64`,
`mac-linux` and `mac-linuxvm` (the tarballs). The first run on the runner
issues one `ttest-tssvc` certificate; later runs reuse it.
