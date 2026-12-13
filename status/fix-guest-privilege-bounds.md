# fix-guest-privilege-bounds: guest workerd unprivileged (#893); hostd bounds guest-supplied stages and connections (#894)

Last update: 2026-12-12 PT. Both audit findings fixed (audit-2026-12 processes PR-04 and PR-05; tracking #855). The maintainer decided #893 as "run workerd unprivileged" (issue comment), so option A was implemented, not the documentation-only option B.

## What changed

### #893: workerd runs as an unprivileged user inside the microVM guest

- `guest/tw-guestd/unpriv_linux.go` (new): the `workerd` user (uid 1000,
  gid 1000); `unprivCmd` / `workerdCmd` set `SysProcAttr.Credential`
  (setgroups to none, setgid, setuid between fork and exec, which also
  drops root's capabilities); `workerdDirs` makes `/run/tailworks` 0755
  (its `app` and `do` dirs are workerd's; `MkdirAll(AppDir, 0700)` used to
  leave the parent 0700, which the unprivileged workerd could not traverse)
  and the DO dir workerd's; `lockConfigDrive` chmods `/dev/vdb` to 0600
  after guestd has read it (devtmpfs already creates the node root-owned;
  there is no udev in the guest); `handToWorkerd` chowns the app dir after
  each extraction (config drive, bundle); `ownDODir` chowns the DO dir once
  the volume is mounted, with a one-time pass over the files of a volume
  written when workerd was root (the dir's owner records that it was done).
- `guest/tw-guestd/main_linux.go`: the three workerd launches (warm-up,
  supervisor, debug `wbench`) use `workerdCmd`; `run()` calls `workerdDirs`
  after `mounts()` and `lockConfigDrive` after `readConfigDrive`;
  `readConfigDrive` and `load` hand the app dir over; `mountVolume` ends in
  `ownDODir`. The DO dir's `MkdirAll` moved into `workerdDirs`. `main()`
  logs `run()`'s result without a nil compare (see `make lint` below).
- `guest/build-image.sh`: `/etc/passwd` and `/etc/group` gain the `workerd`
  user and group (uid/gid 1000), pinned to the Go constants by the test.
- `guest/tw-guestd/unpriv_linux_test.go` (new): `TestWorkerdNotRoot`.
  Everywhere: the command guestd builds carries non-root credentials with no
  supplementary groups, runs `/usr/bin/workerd` in AppDir, the locked drive
  is 0600, and the image build names the same uid. As root (`sudo go test`,
  or the guest): `id -u` under those credentials is 1000, a public file is
  readable, the locked drive is not, and files root extracted (0600/0700)
  are readable once handed over and owned by 1000:1000.
- Docs: `docs/microvm.md` (a bullet under "Each VM" and a sentence in the
  macOS guest section), `docs/containers.md` (the CtlToken bullet),
  `docs/security-model.md` (tier row), `security/THREAT-MODEL.md` (both
  microVM rows), `guest/proto/proto.go` (CtlToken comment).

What the unprivileged workerd still has: its own app dir (read/write; the
generated config mounts the assets disk `writable = false` and only
`/run/tailworks/do` writable), the DO dir, `/tmp` and `/dev/shm` (1777), the
read-only image, and TCP to the host gateway. What it lost: the config
drive (the control-channel token), ptrace of guestd, forging its VM's
reports, mounts, the clock, the block devices. The VM boundary is unchanged;
this is the in-guest layer behind it.

### #894: hostd bounds what a guest can make it keep

- `hostd/vm/agentbounds.go` (new): `maxGuestStages = 64`,
  `maxGuestStageKey = 64`, `maxGuestHandshakes = 64`; `mergeGuestStages`
  drops keys longer than the bound and new keys past the cap (known keys
  still update).
- `hostd/vm/agent.go`: `setGuestStages` uses `mergeGuestStages`; `route`
  counts connections waiting for their first line (`handshakes`) and closes
  the ones past `maxGuestHandshakes` at once, logging one warning per boot
  (`handshakeRefused`), and releases the slot as soon as the line is read or
  the read fails. Legit guests hold a slot for microseconds (guestd writes
  its hello at once; exec streams likewise).
- `hostd/vm/agentbounds_test.go` (new): `TestSetGuestStagesBounded` (the
  merge directly, then a fake guestd over the control channel sending a
  10k-key `ready` with a 4 KiB key: at most 64 keys kept, none over 64
  bytes, the boot's keys kept and still updated) and `TestAcceptCtlConnCap`
  (192 silent TCP connections to `acceptCtl`: exactly 64 held, 128 closed;
  after they go away the counter returns to 0 and a real hello becomes the
  control channel and answers an op).

Both tests failed before the fix (10003 stages kept; 192 of 192 held) and
pass after.

### Ledger

`security/LEDGER.md`: rows `H-guest-workerd-root` and
`H-guest-stages-unbounded` set to **fixed** in place with the test names.
Nothing appended.

## Commands run

- `go test -count=1 -run 'TestSetGuestStagesBounded|TestAcceptCtlConnCap' ./hostd/vm/` before the fix: FAIL (`10003 guest stages kept after a flood, want ≤ 64`; `192 of 192 silent connections held open, 0 refused; want 64 held, 128 refused`). After: ok.
- `go test -count=1 ./hostd/vm/...` (macOS): ok for `hostd/vm`, `hostd/vm/helper`, `hostd/vm/helperapi`, `hostd/vm/vzapi`.
- `go test -count=1 ./guest/... ./docs/... ./security/...` (macOS): ok.
- `GOOS=linux GOARCH=arm64 go vet ./guest/... ./hostd/vm/...` and `GOOS=linux GOARCH=amd64 go vet ./guest/... ./hostd/vm/...`: ok.
- Lima `twd-dev` (Linux arm64, Go 1.27.5), tree copied in:
  - `go test -count=1 -v -run TestWorkerdNotRoot ./guest/tw-guestd/` before the fix: FAIL (`workerd would run with guestd's own credentials (root)`), as user and as root.
  - after the fix, as user: PASS (logs that the exec checks need root); as root (`sudo -n env ... go test -count=1 -v -run TestWorkerdNotRoot ./guest/tw-guestd/`): PASS, exec checks included.
  - `go test -count=1 ./guest/... ./hostd/vm/...`: ok for `guest/proto`, `guest/tw-guestd`, `hostd/vm`, `hostd/vm/helperapi`, `hostd/vm/vzapi`. `hostd/vm/helper` fails `TestMakeScratchNeverReusesAFile` with `chown ...: operation not permitted`: untouched by this branch (no file in `hostd/vm/helper` changed) and specific to this VM's user, whose uid (501) is not its gid (1000), so the test's chown to its own uid as gid is refused.
- `make lint`: the first run failed staticcheck SA4023 at `main_linux.go:112` (`run never returns a nil interface value`, so `if err := run(); err != nil` is always true). That is correct at runtime: `run()`'s success paths (`superviseWorkerd`, `runContainer`) block for the life of the VM, so it returns only on failure; staticcheck could now prove it. `main()` logs `run()`'s result without the nil compare (the reboot after it was already unconditional). Second run: exit 0 (api-check, compat-check, changes-check, gofmt, vet, staticcheck, vulncheck, the tagged vets, check-secrets).

## Skipped

- `make e2e-vm` / `make e2e-compat`: need a KVM host (or the tailnet
  credentials); not available here. The guest change is covered by the unit
  test's as-root exec checks and both Linux vets; the first VM boot in CI's
  nightly or on a KVM host is the end-to-end check. The full `make test`
  ran in CI only (eight branches building on this machine at once).
- `make guest-image` was not rebuilt here; `bash -n guest/build-image.sh`
  passes and the passwd/group lines are pinned by `TestWorkerdNotRoot`.

## Follow-ups (not done here)

- The app dir could be read-only for workerd (root-owned, group-readable)
  rather than owned by it: the generated config never writes there. Kept
  writable to avoid an untestable-here runtime EACCES; worth doing once a
  KVM run can confirm it.
- `agent.readCtl` keeps up to 256 guest events of up to 4 MiB each (the
  scanner's cap) and the last `workerd-exit` error string unbounded; both
  are pre-existing bounds the audit did not raise.
