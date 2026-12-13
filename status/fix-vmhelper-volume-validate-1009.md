# fix-vmhelper-volume-validate-1009

Last update: 2026-12-12 PT. tw-vmhelper checks `StartRequest.Volume` before it takes a slot (#1009).

## What changed

- `hostd/vm/helper/volcheck_linux.go` (new): `checkVolume`, the pure
  volume checks (32-byte key; non-empty name, at most 256 bytes, no NUL or
  newline), moved out of `volumes.attach`.
- `hostd/vm/helper/session_linux.go`: `start` calls `checkVolume` next to
  its other field checks, before `allocSlot`, so a bad volume is refused
  with `bad_request` before any netns, chroot or vsock listener exists.
- `hostd/vm/helper/volume_linux.go`: `volumes.attach` calls `checkVolume`
  (same checks as before; still covers the attach-later path).
- `hostd/vm/helper/volcheck_linux_test.go` (new):
  `TestStartChecksVolumeFirst` runs `start` on a slot-less `Server`: a good
  volume reaches `allocSlot` (capacity), each bad volume (31/33/0-byte key,
  empty, NUL, newline, 257-byte name) is a `bad_request`.

Kept clear of PR #995's lines in `session_linux.go` (it doesn't touch the
up-front checks or `volume_linux.go`).

## Harness part of the issue: not done here

The issue also says to drop the `miss` gate in `FuzzStartRequestValidation`
(`hostd/vm/helper/fuzz_validate_linux_test.go`) and move the check into
`wantStart`. That harness and its seeds are not on master or any pushed
branch (issue #940, branch `fuzz-host-channels`, is still open with no PR),
so there is nothing to edit. Whoever lands #940 should add the volume
check to `wantStart` directly with no gate; with this fix, the 31-byte-key
and empty-name seeds are ordinary refusals. The `TW_FUZZ_STRICT=1` "Done
when" command can't run until then; `TestStartChecksVolumeFirst` covers
the same inputs.

## Tests

- `GOOS=linux go vet ./hostd/vm/helper/` and `GOOS=linux go test -c`: ok.
- Linux test binary (`GOOS=linux CGO_ENABLED=0 go test -c`) run in an
  alpine container: `-test.run 'TestStartChecksVolumeFirst|TestRT3_H16_BaseGuard' -v`
  both PASS; the whole package PASS with `-test.skip TestSweepDeadInProcess`
  (that test needs iproute2 netns support the busybox container lacks; it
  doesn't touch this code).
- `make changes-check`: ok (no upgrade-relevant paths changed).
- `make lint test` after merging origin/master: could not complete locally.
  The machine's data volume was full (under 300 MiB free, shared by ~10
  agents); staticcheck's linux pass failed with `no space left on device`,
  so its darwin pass reported `hostd/vm/configdrive.go` helpers as unused
  (an artifact of the missing linux pass, not this change). Ran instead:
  `GOOS=linux bin/lint/staticcheck ./hostd/vm/helper/` ok,
  `GOOS=linux go vet ./hostd/vm/helper/` ok, `gofmt -l` clean. Relying on
  CI for the full `make lint test`.
- Skipped: `make e2e-vm` (needs KVM; this is a Mac).
