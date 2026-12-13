Last update: 2026-12-12 17:45 PT. Fix committed and verified on the tree merged with origin/master; not pushed (the lead pushes and opens the PR).

# fix-vmhelper-sandboxed-peer

Fix for the withheld High finding of the December 2026 audit (processes
workstream, `security/AUDIT.md`): the microVM tier's root helper
authorized a connection by peer uid alone, after reading the peer's first
request, and process-tier workloads run as hostd's user. Ledger row
`H-vmhelper-tenant-reach` (**fixed**); `security/RED-TEAM.md` note of
2026-12-12.

## What changed

- `hostd/vm/helper/helper_linux.go`: `serveConn` reads the peer's uid and
  pid (`peerCred`), refuses a uid that is not allowed and a peer that
  carries a sandbox's marks before the first `ReadRequest`, then serves.
  `refuse` writes the refusal and drains the peer's first packet unparsed
  (2 s deadline), because a unix socket closed with unread data resets the
  connection and the peer would read the reset instead of the refusal (the
  first VM run showed exactly that through `helperapi.Ping`). The in-loop
  uid check is gone; the pre-read one supersedes it. `Server.sandboxed` is
  the injectable predicate (nil: `procsb.Confined`).
- `internal/procsb/peer_linux.go`: `Confined(pid)`: no_new_privs and at
  least one seccomp filter, judged without the caller's own filter count
  as the baseline. Fails closed on an unknown pid.
- `hostd/vm/helperapi/api.go`: `Do` reports a refusal that arrives before
  or while it asks (the write may fail with EPIPE/ECONNRESET, or the
  connection may close with the refusal queued) instead of a broken pipe
  or a bare "connection closed". Protocol version unchanged.
- `cmd/tw-vmhelper/main_linux.go`: comment.
- Docs: `docs/microvm.md`, `docs/security-model.md` (Linux "Unix sockets"
  cell), `security/THREAT-MODEL.md` (B1).
- `security/LEDGER.md` row and run-log line; `security/RED-TEAM.md` note;
  `changes/fix-vmhelper-sandboxed-peer.md` (kind: security).
- Tests: `hostd/vm/helper/peer_linux_test.go`
  (`TestServeConnRefusesSandboxedPeer`, `TestServeConnRefusesBeforeRead`),
  `internal/procsb/confined_linux_test.go` (`TestConfined`). Linux only.

## Why `Confined` and not `Sandboxed`

`procsb.Sandboxed` compares the peer's seccomp filter count with the
caller's: right for hostd's sockets, whose peers hostd launched (a
workload has hostd's filters plus the launcher's). The helper is not the
peer's ancestor. Its unit (`cmd/tw/host_setup_linux.go`) sets
`NoNewPrivileges=yes` and no `SystemCallFilter=`, so today it has no
filters and `Sandboxed` would happen to work; a `SystemCallFilter=` added
later would give the helper one filter, and a workload with one filter
would pass `n > self`. hostd's unit (`cmd/tw/service.go`, `tw up
--service`) sets neither `NoNewPrivileges` nor `SystemCallFilter`, and
hostd never applies a procsb profile in-process (only the launcher child
does), so hostd carries neither mark and is never refused. `Confined`
judges the peer alone: no_new_privs and at least one filter.

## Commands run and results

- `GOOS=linux GOARCH=arm64 go vet ./hostd/vm/helper/... ./internal/procsb/... ./cmd/tw-vmhelper/... ./hostd/vm/helperapi/...`: ok. Same with `GOARCH=amd64`: ok.
- Lima VM `twd-dev` (Ubuntu, kernel 6.8.0-155-generic, Go 1.27.5, Landlock ABI 4, non-root uid), branch copied in with `git archive`:
  - `GOTOOLCHAIN=local go test -count=3 -run "TestConfined|TestServeConn" ./hostd/vm/helper/ ./internal/procsb/`: `ok hostd/vm/helper 12.068s`, `ok internal/procsb 0.080s`.
  - `go test -count=1 ./hostd/vm/helper/ ./internal/procsb/ ./hostd/vm/helperapi/`: procsb `ok 2.036s`, helperapi `ok 0.036s`; helper FAIL only in `TestMakeScratchNeverReusesAFile` (`chown ...: operation not permitted`: needs root; the file is untouched by this branch).
  - As root (`sudo -n`): `TestServeConnRefusesSandboxedPeer` PASS, `TestServeConnRefusesBeforeRead` SKIP (root is always allowed), `TestMakeScratchNeverReusesAFile` PASS.
  - After merging origin/master: targeted run `ok hostd/vm/helper 4.039s`, `ok internal/procsb 0.024s`; `ok internal/procsb 0.559s`, `ok hostd/vm/helperapi 0.003s`.
- `make lint` on the merged tree: `check-secrets: ok`, exit 0.
- `make test` on the merged tree: 74 packages ok, one FAIL: `TestHostd/KillFailsFast`, `streaming caller failed 559.544625ms after the mgmt kill` (a 500 ms wall-clock bound, under the full parallel run). `go test -count=1 -run '^TestHostd$' ./hostd/` alone: `ok 18.276s`. The process-tier kill path; nothing of this change is on it.

## Not done, by design

- The socket's mode (0666) and the shared-host checks are unchanged: a
  separate, behaviour-changing decision.
- #891's connection caps and deadlines stay open. The pre-read refusal and
  the 2 s drain deadline now bound an unauthorized silent peer, which
  before held a goroutine in `ReadRequest` indefinitely.
- `make e2e-vm` not run: it needs a KVM host, and the amd64 test host did
  not answer.
- Passing the Node unix listener as a file descriptor (so a unix-listen
  Node app keeps no `socket(AF_UNIX)`) is defence in depth for later.
