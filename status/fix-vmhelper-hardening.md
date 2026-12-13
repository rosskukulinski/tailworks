Last update: 2026-12-12 19:02 PT. Fixes for #891, #892 and #895 committed and verified in the Lima VM; PR opened.

# fix-vmhelper-hardening

Three findings of the December 2026 audit (processes workstream,
`security/audit-2026-12/processes.md`) in the microVM tier's root helper
(`hostd/vm/helper`, `cmd/tw-vmhelper`). Ledger rows `H-vmhelper-sock-dos`
(#891), `H-vmhelper-attach-race` (#892) and `H-vmhelper-path-follow` (#895),
all now **fixed**. Builds on PR #958 (`fix-vmhelper-sandboxed-peer`), which
moved the uid check ahead of the first read and added `refuse`.

## What changed

- **#891, connection limits** (`hostd/vm/helper/conncap_linux.go`, new):
  `admit` judges a connection before anything is read (uid, then sandbox
  marks, then the cap) and counts the served ones; at most
  `Config.MaxConns` are served at once (new field, `maxConns` in
  `vmhelper.json`, default `maxVMs` + 64: one per VM, one per base
  snapshot, pings); the next gets a `capacity` refusal through the
  existing `refuse` (kept as it was, now with a code), so hostd reads the
  reason. One uid has at most 8 refusals in flight (`maxRefusingPerUID`);
  beyond that its connections are closed without a word, so a flood from a
  uid that is not allowed holds at most 8 goroutines for 2 s each and
  never reaches the served cap. An admitted peer has 10 s to send its
  first packet (hostd sends it right after dialling); after it the
  connection idles for the VM's lifetime. `helperapi.ReadRequest` waits
  for a packet with a one-byte peek (no buffer while a connection idles),
  then reads into `helperapi.MaxRequest` (64 KiB) instead of 1 MiB, and
  refuses a truncated (larger) packet as a bad request.
- **#892, volume publish/release** (`hostd/vm/helper/volpublish_linux.go`,
  new): `publishVol` and `takeVol` take the session's volume lock;
  `releaseVolume` (the exit path) marks the session released, and an
  `attach` that publishes after that releases the volume itself and fails.
  The lock is never held across cryptsetup, so the exit path does not wait
  on it. `Server.vols` is the small `volumeStore` interface so the test
  can fake the store.
- **#895, no-follow opens** (`hostd/vm/helper/jailpath_linux.go`, new):
  every helper-side open of a path under a VM's chroot (owned by the jail
  uid, so the VMM's once it runs) goes through `openJailEntry`: one path
  component, `openat` relative to the chroot with `O_NOFOLLOW` (and
  `O_NONBLOCK`, so a planted FIFO does not block the helper), then a check
  on the fd. `memdump` and the base snapshot's `config.tar` use
  `openJailFile` (a regular file of the jail uid, one link); the snapshot
  files are renamed out of the chroot and then `claimJailFile`d the same
  way before they become root's; the volume node after `Mknod` is given to
  the jail uid by `chownJailNode` (checked to be root's block node of that
  device, then `fchownat` on the fd); Firecracker's API socket is dialled
  by `dialJailSock` (the socket inode pinned and checked, connected to
  through `/proc/self/fd`). Files the helper creates are chowned on the
  open fd (`copyFile`, `makeScratch`, the volume slot); socket paths and
  the chroot directory with `Lchown`.
- `docs/microvm.md`: the helper paragraph names the limits.
  `security/LEDGER.md`: the three rows edited in place.
  `changes/fix-vmhelper-hardening.md` (kind: security; operator action: run
  `tw host setup --microvm` again, as the helper is root-owned).
- Tests (Linux): `hostd/vm/helper/conncap_linux_test.go`
  (`TestServeConnDropsSilentPeer`, `TestServeConnCapsConnections`,
  `TestServeConnCapsRefusalsPerUID`, `TestReadRequestBounded`),
  `volpublish_linux_test.go` (`TestAttachReleasesOnConcurrentCleanup`),
  `jailpath_linux_test.go` (`TestMemdumpNoFollow`, `TestDialJailSock`,
  `TestChownJailNodeNoFollow` (root), `FuzzHelperPaths`). All were written
  first and failed against master (the scaffolding commit run, below).

## Decisions

- The per-uid cap is on refusals in flight, not on served connections.
  VM slots are global (`MaxVMs`), so a per-allowed-uid cap on served
  connections would equal the total for the one hostd per uid the tier
  runs; what one uid must not be able to do is fill the served cap with
  connections the helper refuses, and that is what the refusal cap bounds.
- The first-packet deadline covers only the first packet: a VM's
  connection legitimately idles for its lifetime, and `ReadRequest` now
  holds no buffer while it does.
- `O_NOFOLLOW` on the final component rather than `openat2`: the names
  are constants, one component each, under a chroot whose parents are
  root-owned, so the two are equivalent here, and `O_NOFOLLOW` works on
  every kernel the tier supports.

## Commands run and results

- Red run (tests against master's behaviour, scaffolding only), Lima VM
  `twd-dev` (kernel 6.8.0-155, Go 1.27.5, uid 501): `go test -count=1 -run
  "TestServeConn|TestReadRequestBounded|TestAttachReleases|TestMemdumpNoFollow|TestDialJailSock|TestChownJailNode|FuzzHelperPaths" ./hostd/vm/helper/`:
  FAIL in TestServeConnDropsSilentPeer (i/o timeout: never hung up),
  TestServeConnCapsConnections (third connection served),
  TestServeConnCapsRefusalsPerUID (ninth refusal written),
  TestReadRequestBounded (a 65569-byte request read), TestMemdumpNoFollow
  (the symlink was opened and read), TestAttachReleasesOnConcurrentCleanup
  (volume still attached after cleanup).
- Green, same VM, non-root: `GOTOOLCHAIN=local go test -count=1
  ./hostd/vm/helper/... ./hostd/vm/helperapi/...`: `ok hostd/vm/helperapi
  0.002s`; helper FAIL only in `TestMakeScratchNeverReusesAFile` (`chown
  ...: operation not permitted`), which fails the same way on untouched
  master in this VM (uid 501 is not in gid 501; it passes as root).
- Same VM, root (`sudo -n`): `TestServeConnDropsSilentPeer`,
  `TestServeConnCapsConnections`, `TestReadRequestBounded`,
  `TestMemdumpNoFollow`, `TestDialJailSock`, `TestChownJailNodeNoFollow`,
  `TestServeConnRefusesSandboxedPeer`, `TestMakeScratchNeverReusesAFile`,
  `TestAttachReleasesOnConcurrentCleanup` PASS; the two uid tests SKIP
  (root is always allowed). `ok 3.252s`.
- `go test -count=1 -race -run "TestServeConn|TestReadRequestBounded|TestAttachReleases|TestMemdumpNoFollow|TestDialJailSock|FuzzHelperPaths" ./hostd/vm/helper/`: `ok 6.295s`.
- `go test -run XXX -fuzz=FuzzHelperPaths -fuzztime=30s ./hostd/vm/helper/`:
  PASS (corpus 106; the exec rate is low because each input makes two temp
  dirs and the engine minimizes the fs-heavy interesting ones).
- Locally: `GOOS=linux GOARCH=arm64 go vet ./hostd/vm/... ./cmd/tw-vmhelper/...`
  and the same with `GOARCH=amd64`: ok. `make lint`: see the PR.

## Not done

- `make e2e-vm` (the lead asked to skip it: it needs a KVM host with the
  guest image and kernel built; the Lima VM has `/dev/kvm` but no node/npm
  for `guest/build-image.sh`, and its guest images are a month old). The
  boot path's two new calls are covered without a boot: `TestDialJailSock`
  connects to a real listener through the checked `/proc/self/fd` inode on
  this kernel, and `TestChownJailNodeNoFollow` (root) covers Mknod →
  `chownJailNode`. The remaining assumption is that Firecracker's
  `api.sock` is owned by the jail uid, which holds because the jailer
  `setuid`s before it execs Firecracker, which binds the socket.
- The full `make test` ran in CI only (eight branches were being built on
  this machine).
- Not in scope: the socket's 0666 mode; a per-allowed-uid cap on served
  connections (see Decisions).
