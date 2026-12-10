Last update: 2026-12-09 PT. Issue #489: daemon flag removals, sectioned -help, tw up's timing defaults.

## What changed

- **Removed flags (hidden, ignored with a warning, for one release):**
  tw-hostd `-vm-kernel -vm-rootfs -vm-helper -firecracker -jailer -vz-vmm
  -vm-container-kernel -container-image-cache -install-prefix`
  (`cmd/tw-hostd/deprecated.go`, next to #530's `-default-tier`), and
  tw-mgmt `-version` (`cmd/tw-mgmt/deprecated.go`). `tw up` stops passing
  `-version`. `-tsnet-logs`, `-default-tier` handling, `-warm-key-ttl`
  and `-image-aliases` are kept, as the issue says.
- **Env overrides** read by the tw-hostd binary only (`cmd/tw-hostd/vmenv.go`):
  `TW_VM_KERNEL`, `TW_VM_ROOTFS`, `TW_VM_HELPER`, `TW_VM_CONTAINER_KERNEL`,
  `TW_VZ_VMM`, plus `TW_VM_FIRECRACKER` / `TW_VM_JAILER` (the names
  `e2e/dataplane` already used for the root-without-helper path).
- **Flag registration** moved to `internal/hostdrun/flags.go`
  (`RegisterFlags`, `Flags.Options`). Both daemons print `-help` in
  sections through `internal/flagsections`. tw-hostd: Identity and
  topology, Timing, Security, Process tier, microVM tier, Containers, R2
  backend, Replicated Durable Object storage, Development and test.
  tw-mgmt: Identity and topology, Store and custody, Security and API
  limits, Kills and reaping, Warm keys, Image registry, Retention,
  Development and test (`-local-dev -socket -host-token-file
  -rotate-host-token`, with the new `-rotate-host-token` usage).
  `-tsnet-tags` help spells out the Headscale rule.
- **Timing:** `hostd.DefaultHeartbeat` 1 s, `hostd.DefaultKillTombstone`
  12 s (`hostd/timing_defaults.go`), `mgmt.DefaultDeviceDeleteDelay` 8 s
  (`mgmt/devicedelete_default.go`), used by the daemon flags,
  `hostdrun.withDefaults`, `hostd.New` and `tw up`. `mgmt.Config` and
  `mgmtd.Options` zero still delete the device inline. Both help texts
  carry the "delay < tombstone" hint; tests keep the spelled-out numbers
  equal to the constants without linking hostd into tw-mgmt or mgmt into
  tw-hostd.
- Required control URL errors name the value
  (`https://controlplane.tailscale.com` or the Headscale URL).
- `e2e/multimgmt` pins `-device-delete-delay 0` (its I6 invariant checks
  deletes right after the run; H07 covers the delay).
- `e2e/dataplane` containers loop passes the VM assets through the
  environment.
- Docs: limits.md (timing rows, cites `flags.go`; `TestLimitsDocCitations`
  now resolves `x.KindVar(&v, "flag", …)`), locks.md, hosts.md,
  containers.md, INSTALL.md, services.md and postgres.md (complete HA
  commands), guest/kernel/README.md, ADR-028 and ADR-041 dated notes.
- Not done: the optional `-rotate-host-token` default flip (out of scope
  per the maintainer).

## Tests

After merging origin/master (2026-12-09):

- `make lint`: pass.
- `make test` (offloaded to mbp with `mbp-test.sh test`): pass.
- `make e2e-locks`, `make e2e-queues`, `make e2e-observability`,
  `make e2e-placement`, `make e2e-upgrade`: pass.
- `make e2e-multimgmt`: first run S2–S5 passed, then S6 onward failed
  because another worktree's `e2e-multimgmt` run recreated the shared
  `tw-mm-pg` container mid-run (Postgres EOFs, replicas with the other
  run's setec URL). Rerun alone afterwards: pass (all 25 tests, S1–S12
  and H01–H24).
- CI: the first run failed `cmd/tw TestCLILink` (tw logs got connection
  refused from mgmt's tailnet node after 64 s; embedded `tw up`, no daemon
  flags involved). It passed locally twice (`-count=2`) and on the CI
  rerun; ci-ok is green.
- Targeted: `go test ./cmd/tw-hostd ./cmd/tw-mgmt ./internal/hostdrun
  ./internal/flagsections ./docs ./internal/mgmtd`.
- Not run: `e2e-dataplane-vm` (its container loop changed to the env
  overrides; needs KVM or vz assets). `go vet` covers it under both tags
  and GOOS=linux through `make lint`.
