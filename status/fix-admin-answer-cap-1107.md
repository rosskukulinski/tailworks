Last update: 2026-12-13 13:10 PT. hostd reads at most 64 KiB + 1 of the runtime's admin answer and keeps the transport error; vmhelper reads at most 64 KiB of the Firecracker API answer and quotes 256 bytes of it, escaped (#1107).

# fix-admin-answer-cap-1107

Issue #1107, a follow-up found while fixing #1104
(`status/fix-error-catalog-round2-1104.md`, "Found, not fixed").

## What was wrong

- `(*instance).admin` (`hostd/workload.go`) sent one request to the
  runtime's `/_tw/admin` and read the whole answer with `io.ReadAll`, no
  cap. A transport error came back as `0, nil`, so the cause was lost.
  hostd calls it to deliver approvals, for in-process kills and for both
  health probes (`waitHealthy` at a deploy, `watchRecovery` after a
  restart), which ask every instance. The runtime is the sandboxed side:
  tenant code shares a Node app's process with the platform wrapper,
  workerd after a V8 escape can answer itself, and a microVM's guest is
  the tenant's. Over a local socket, `inst.direct`'s 10 s timeout is
  enough to stream gigabytes into hostd, which serves every tenant on the
  host.
- `(*session).call` (`hostd/vm/helper/session_linux.go`) read the jailed
  Firecracker API answer the same way and put its raw text into its
  error, which reaches hostd's log and `tw`. A VMM compromised from the
  guest writes that answer.

## What changed

- `hostd/instadmin.go` (new): `admin` moved here, and nothing of it is
  left in `workload.go`. It reads through
  `io.LimitReader(resp.Body, adminAnswerMax+1)`, with
  `adminAnswerMax = 64 << 10`, the bound `cron.go` puts on the cron
  answer. An answer over the cap is a failed call, not a truncated
  success: the body is closed unread, which drops the connection, and
  `admin` returns an error. The signature is now `(int, []byte, error)`.
  A transport error, a body read that breaks off, or an answer over the
  cap is an error with status 0 and no answer.
- The four callers:
  - Approval delivery (`hostd/approvals.go`, `approvals_delivery.go`):
    `deliveryError` takes the error. An error means no answer, so the
    decision gets `503 upstream_unavailable` "approval delivery: workload
    <name> did not answer", which is #1104's rule for an unreachable
    runtime. The error's text goes only to the "approval not delivered"
    log line (`err=`, through `netd.Redact`, clipped to 512 runes by
    `printable`), never to the approver.
  - In-process kill (`hostd/kill.go`): the error, and the "object not
    stopped in workerd" log line, say why. That is the transport error
    (through `netd.Redact`, clipped to 512 runes) or the over-cap error.
    A non-200 answer keeps its old error.
  - Health probes (`waitHealthy` in `hostd/workload.go`, `watchRecovery`
    in `hostd/restart.go`): an error is "not healthy", as status 0 was.
- `hostd/vm/helper/session_linux.go`: `call` reads through
  `io.LimitReader(resp.Body, apiAnswerMax)` (64 KiB). For a non-2xx
  answer, its error quotes the answer trimmed, at most its first
  `apiExcerptMax` (256) bytes (`…` when clipped), escaped by
  `termsafe.String`. That is the shared escaper `tw` uses, so this adds
  no new one. termsafe writes at most 4 bytes per byte, so the excerpt
  stays under 1 KiB.
- `security/LEDGER.md`: new row `H-runtime-admin-answer-cap`, placed after
  `H-approval-host-error` (the same code path, found fixing #1104).
- No docs change. `docs/errors.md` (`upstream_unavailable`) already
  covers "approval delivery: …" with the cause in the host's log.
  `docs/limits.md` lists no internal read caps (`cron.go`'s 64 KiB isn't
  there either).

## Tests

New tests:

- `hostd/instadmin_internal_test.go`:
  - `TestAdminAnswerCap`: a fake runtime serves `/_tw/admin` on a unix
    socket, dialled as `workload.go` dials workerd's. Answers of 64 KiB,
    64 KiB + 1 and 16 MiB, all at status 200. The first comes back whole.
    The other two are errors with status 0, and hostd read at most
    `adminAnswerMax`+1 bytes of each (counted on the body). With an answer
    over the cap, `waitHealthy` says "did not become healthy" and
    `watchRecovery` keeps the workload in crashloop. With the answer at
    the cap, both see it healthy.
  - `TestAdminRefused`: the runtime's socket file is left with nothing
    accepting on it. `admin` returns `ECONNREFUSED` (it used to return
    0, nil).
  - `TestKillInProcessNoAnswer`: a transport error that names a
    `tskey-` secret and is 4 KB long, and a 200 answer over the cap. Both
    make the in-process kill fail after one retry. The error and the log
    line say why, redacted and clipped, with no secret.
- `hostd.TestApprovalDeliveryCodes` (#1104's test) gains `too-long`: a
  200 answer over the cap is `503 upstream_unavailable` "did not answer"
  on both surfaces, nothing is decided, and the log has `err=` for it and
  for `no-answer`.
- `hostd/vm/helper/apicall_linux_test.go`, `TestCallAnswerBounded`: a
  fake Firecracker API socket in a temp chroot, dialled through
  `dialJailSock` as the helper does. Firecracker's own refusal is quoted
  as before. A control-character answer (ESC, OSC, BEL, CR LF, NUL, DEL,
  U+009B, U+202E, invalid UTF-8) is quoted escaped. A 400 of 16 MiB is
  quoted as 256 bytes plus `…`. A 200 of 16 MiB is a success. The helper
  read at most 64 KiB of each.

Runs, macOS arm64 (Go 1.27.5) unless noted, 2026-12-13:

- `make lint` on the merge with origin/master (e93d9b8c, master at
  8322c027, which has #1105's tagged vet and staticcheck): ok.
  `check-changes: ok (no upgrade-relevant paths changed)`,
  `scripts/vet.sh`, `scripts/staticcheck.sh`, govulncheck "No
  vulnerabilities found", `check-secrets: ok`. Before #1105 landed,
  `make lint` on the branch was ok too.
- `make test` on e93d9b8c, started at a 1-minute load average under 16:
  exit 0 (5:07). 75 Go packages ok under `-race`, the `TestPanicIsolation`
  run ok, the untagged `e2e/` tests ok (`e2e/compat`, `e2e/multimgmt`,
  new with #1105), and the JS suites 7/7, 11/11, 76/76, 16/16 and 3/3.
- `make test` before #1105 landed (the branch on 4ee630be), started at a
  1-minute load average under 16: exit 0 (4:49). 75 Go packages ok under
  `-race`, the `TestPanicIsolation` run ok, and the JS suites 7/7,
  11/11, 76/76, 16/16 and 3/3.
- `go test -race ./hostd/ -run 'Admin|Approval|Kill|Restart|Health'`: ok,
  24 tests (34.8 s), and ok again on e93d9b8c (24 tests). That includes
  `TestWorkerdWrapperKilled`, `TestKillViaHeartbeat` and
  `TestPythonWorkflowSurvivesRestart` (real workerd). The first run,
  before `make test`'s `npm ci`, skipped those three.
- `go test -race ./hostd/ -run 'TestAdminAnswerCap|TestAdminRefused|TestKillInProcessNoAnswer|TestApprovalDeliveryCodes' -count=10`:
  ok.
- `make changes-check`: `check-changes: ok (no upgrade-relevant paths
  changed)`, so no `changes/` fragment.
- The issue's `git grep -n 'io.ReadAll(' … | grep -v LimitReader` prints
  nothing.
- Lima `twd-dev` (Linux arm64, Go 1.27.5), with the branch copied in
  by `git archive`: `GOTOOLCHAIN=local go test ./hostd/vm/helper/ -run
  TestCallAnswerBounded` ok (and `-count=3`), and `go test -race
  ./hostd/vm/helper/ -skip TestMakeScratchNeverReusesAFile` ok on
  e93d9b8c. That test fails there on origin/master too (see below).

Checked to fail without the fix:

- Master's `admin` behaviour behind the new signature (no cap, error
  dropped): `TestAdminAnswerCap` fails. The 64 KiB + 1 and 16 MiB answers
  come back whole at 200, all 16 MiB is read, and `waitHealthy` reports
  healthy. `TestAdminRefused` fails (0, nil). `TestKillInProcessNoAnswer`
  fails ("workerd answered 0", and the over-cap 200 counts as
  confirmed). `TestApprovalDeliveryCodes` fails: `too-long` is decided,
  11 of 12 stay pending, and the log has no `err=`.
- Master's `call` in twd-dev: `TestCallAnswerBounded` fails. 16 MiB read
  for both large answers, raw control characters in the error, and all
  16 MiB in it.

Not run:

- `make e2e-vm`, `make e2e-container` (KVM; they drive `session.call`
  against a real Firecracker). There is no KVM here. The change touches
  only how much of an answer is read and the text of a non-2xx error.
- `make e2e-compat`: the runtime wrapper (`hostd/gen`) is unchanged.
- `make e2e-upgrade`: `check-changes` finds nothing upgrade-relevant.
- `make test-pg`, `make e2e-multimgmt`: no mgmt code changed.
- `make cli-docs`: no command, flag or help text changed.

## Found, not fixed

- **Response headers.** No transport hostd or vmhelper uses toward a
  less-trusted peer sets `MaxResponseHeaderBytes`. So net/http reads up
  to its 10 MiB default of the runtime's (or the VMM's) headers per call.
  It quotes a malformed status or header line in the transport error
  (`%q`, so escaped, but as long as the line). `admin`'s callers clip
  that error (512 runes). vmhelper's `call` passes its transport error on
  with `%w`, unclipped. This is bounded per call, not streamed as the
  body was. Setting `MaxResponseHeaderBytes` on `inst.direct`'s transport
  (`workload.go`, a hotspot) and on the helper's API client would close
  it.
- **Answers drained by time, not size.** Three paths read a runtime
  answer into `io.Discard` with no byte cap, bounded only by a timeout:
  `inst.probe` (`service.go`, 1.5 s), `waitNodeHealthy` (`node.go`, 2 s a
  try) and the Node cron answer after its first 1 KiB (`nodecron.go`,
  the cron timeout). They keep nothing, so hostd's memory isn't at stake.
- **Kill error on a non-200 answer.** The in-process kill's error still
  carries up to 256 bytes of the runtime's answer, unescaped
  (`trimReason`), because the issue keeps non-200 behaviour. It reaches
  hostd's log (whose handler quotes it) and the body of the kill push's
  answer, which mgmt doesn't read (`Mgmt.pushTo` keeps only the status).
- **`helper.TestMakeScratchNeverReusesAFile` in twd-dev.** It fails there
  on origin/master as well. `makeScratch` chowns to `(uid, uid)`, and the
  Lima user is uid 501 with gid 1000, so the change to group 501 is
  `EPERM`. This is the environment, not this change.
