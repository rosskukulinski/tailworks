Last update: 2026-12-13 13:40 PT. hostd reads at most 64 KiB + 1 of the runtime's admin answer, 64 KiB of any answer's headers and 64 KiB of an answer it only discards, and keeps the transport error; vmhelper reads at most 64 KiB of the Firecracker API answer's headers and of its body, and quotes 256 bytes of it, escaped (#1107).

# fix-admin-answer-cap-1107

Issue #1107, a follow-up found while fixing #1104
(`status/fix-error-catalog-round2-1104.md`, "Found, not fixed"). The
second round (headers, drains, the kill's excerpt) folds in three items
of the first round's "Found, not fixed", from the review of #1112.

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
- Headers: no client hostd or vmhelper uses toward the runtime or the VMM
  set `MaxResponseHeaderBytes`, so net/http read up to its 10 MiB default
  of an answer's headers per call, and quoted a malformed status or
  header line whole in its error (escaped by `%q`, but as long as the
  line). `call` passed that error on unclipped.
- Drains: the service probe (`inst.probe`), `waitNodeHealthy` and a Node
  cron run read the answer they discard to its end, bounded only by their
  timeouts (1.5 s, 2 s a try, the cron timeout).
- The in-process kill quoted up to 256 raw bytes of a refusal's answer
  (`trimReason`) in its error, which reaches hostd's log and the kill
  push's answer.

## What changed

- `hostd/instadmin.go` (new): `admin` moved here, and nothing of it is
  left in `workload.go`. It reads through
  `io.LimitReader(resp.Body, adminAnswerMax+1)`, with
  `adminAnswerMax = 64 << 10`, the bound `cron.go` puts on the cron
  answer. An answer over the cap is a failed call, not a truncated
  success: `admin` closes the body and returns an error. The signature is
  now `(int, []byte, error)`. A transport error, a body read that breaks
  off, or an answer over the cap is an error with status 0 and no answer.
- Headers, `runtimeHeaderMax = 64 << 10` (`hostd/instadmin.go`):
  - `directClient` builds `inst.direct` for workerd and for a microVM
    (both builds in `workload.go` call it), with
    `MaxResponseHeaderBytes`. `inst.direct` carries the admin requests,
    the probes, cron runs, queue batches and the store admin.
  - A Node app's `inst.direct` (`node.go`) gets `boundHeaders(tr)`: a
    copy, with the bound, of the transport the Node ingress keeps using.
    The ingress passes the app's answer on as it is, as `netd.UnixUpstream`
    does for workerd, so it behaves as before.
  - The intercept client (`interceptClient`, `workload.go`) builds its
    own transport, and gets the same bound.
- Drains: `inst.probe` (`service.go`), `waitNodeHealthy` (`node.go`) and
  the rest of a Node cron answer after its first KiB (`nodecron.go`) read
  through `io.LimitReader(resp.Body, runtimeDrainMax)` (64 KiB), then
  close. Otherwise they behave as before.
- What net/http reads after an early close: when a body is closed before
  its end (an admin answer over the cap, a drain over 64 KiB, `call`),
  net/http (Go 1.27) discards at most 256 KiB more of it, for at most
  50 ms, to keep the connection, and otherwise drops the connection. That
  read is bounded and keeps nothing. The first round said closing the
  body unread drops the connection at once; that was wrong for Go 1.27.
  The Linux run of `TestCallAnswerBounded` showed it when it started
  counting the bytes read off the connection.
- The four callers of `admin`:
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
    A refusal (not 200) quotes its answer through `netd.Redact` and
    `printable` (256 runes, what doesn't print replaced by `?`) instead of
    `trimReason`'s raw 256 bytes.
  - Health probes (`waitHealthy` in `hostd/workload.go`, `watchRecovery`
    in `hostd/restart.go`): an error is "not healthy", as status 0 was.
- `hostd/vm/helper/session_linux.go`: `apiClient` builds the Firecracker
  API client, with `MaxResponseHeaderBytes: apiAnswerMax` (64 KiB). `call`
  reads the body through `io.LimitReader(resp.Body, apiAnswerMax)`. Its
  error quotes, through `apiExcerpt`, at most the first `apiExcerptMax`
  (256) bytes of the trimmed answer (not 2xx) or of net/http's transport
  error, `…` when clipped, escaped by `termsafe.String`. That is the
  shared escaper `tw` uses: `apiExcerpt` only clips and calls it. termsafe
  writes at most 4 bytes per byte, so the excerpt stays under 1 KiB. The
  transport error is no longer wrapped (`%w`). Nothing unwrapped it:
  `errResp` looks for a `*helperapi.Err`, which the jail dialer doesn't
  return.
- `security/LEDGER.md`: row `H-runtime-admin-answer-cap`, placed after
  `H-approval-host-error` (the same code path, found fixing #1104), now
  covering headers, drains and the kill's excerpt.
- No docs change. `docs/errors.md` (`upstream_unavailable`) already
  covers "approval delivery: …" with the cause in the host's log.
  `docs/limits.md` lists no internal read caps (`cron.go`'s 64 KiB isn't
  there either).

## Tests

New tests:

- `hostd/instadmin_internal_test.go`. The tests build `inst.direct` with
  the code under test (`directClient`), dialled as `workload.go` dials
  workerd's socket.
  - `TestAdminAnswerCap`: a fake runtime serves `/_tw/admin` on a unix
    socket. Answers of 64 KiB, 64 KiB + 1 and 16 MiB, all at status 200.
    The first comes back whole. The other two are errors with status 0,
    and `admin` read at most `adminAnswerMax`+1 bytes of each (counted on
    the body). With an answer over the cap, `waitHealthy` says "did not
    become healthy" and `watchRecovery` keeps the workload in crashloop.
    With the answer at the cap, both see it healthy.
  - `TestAdminRefused`: the runtime's socket file is left with nothing
    accepting on it. `admin` returns `ECONNREFUSED` (it used to return
    0, nil).
  - `TestAdminHeaderCap`: headers of 32 KiB come back. Headers of 1 MiB
    make `admin` fail (status 0, no answer, an error), with at most about
    64 KiB read off the connection. The intercept client and a Node app's
    `inst.direct` (`boundHeaders`) fail on them too, and the transport the
    Node ingress keeps passes them on whole.
  - `TestProbeDrainCap`: answers of 16 MiB. The probe (workerd's admin
    health and a Node app's health path), `waitNodeHealthy` and two Node
    cron runs (200 and 500) read at most 64 KiB of the body (the cron
    runs 1 KiB + 64 KiB). The outcomes are as before: healthy, healthy,
    healthy, ok, and an exception that quotes the 500's answer.
  - `TestKillInProcessNoAnswer`: a transport error that names a `tskey-`
    secret and is 4 KB long, a 200 answer over the cap, and a 500 whose
    4 KB answer has control characters, a bidi override and the secret.
    Each fails the in-process kill after one retry. The error and the log
    line say why, redacted and clipped, with no secret and nothing that
    doesn't print.
- `hostd.TestApprovalDeliveryCodes` (#1104's test) gains `too-long`: a
  200 answer over the cap is `503 upstream_unavailable` "did not answer"
  on both surfaces, nothing is decided, and the log has `err=` for it and
  for `no-answer`.
- `hostd/vm/helper/apicall_linux_test.go`, `TestCallAnswerBounded`: a
  fake Firecracker API socket in a temp chroot, reached through the
  helper's own client (`apiClient`, `dialJailSock`). Firecracker's own
  refusal is quoted as before. A control-character answer (ESC, OSC, BEL,
  CR LF, NUL, DEL, U+009B, U+202E, invalid UTF-8) is quoted escaped. A
  400 of 16 MiB is quoted as 256 bytes plus `…`. A 200 of 16 MiB is a
  success. The helper read at most 64 KiB of each body. Headers of 1 MiB
  are an error, with at most about 64 KiB read off the connection. A
  malformed header line of 32 KiB with control characters gives net/http's
  error, clipped to 256 bytes plus `…` and escaped.

Runs, macOS arm64 (Go 1.27.5) unless noted, 2026-12-13.

Second round (head e4dbfa9e, then the status commit; origin/master still at 8322c027, merged in
the first round, so no new merge):

- `make lint` on 03c5b244: ok (1:02). `check-changes: ok (no
  upgrade-relevant paths changed)`, `scripts/vet.sh`,
  `scripts/staticcheck.sh`, govulncheck "No vulnerabilities found",
  `check-secrets-test` and `check-secrets` ok.
- `make test` on 03c5b244 (the same code as e4dbfa9e but for one test's
  doc comment), started at a 1-minute load average of 13.2: exit 0
  (4:27). 75 Go packages ok under `-race`, the `TestPanicIsolation` run
  ok, the untagged `e2e/` tests ok (`e2e/compat`, `e2e/multimgmt`), and
  the JS suites 7/7, 11/11, 76/76, 16/16 and 3/3. No failures, so no
  reruns. (A first start at a load of 17 was stopped and restarted
  under 16.)
- `go test -race ./hostd/ -run
  'Admin|Approval|Kill|Restart|Health|Probe|Cron|Node'` on e4dbfa9e: ok,
  63 tests, none skipped (40.9 s). That includes the real-workerd
  `TestWorkerdWrapperKilled`, `TestKillViaHeartbeat` and
  `TestPythonWorkflowSurvivesRestart`, and the Node tier's `TestNodeCron`,
  `TestNodeSecrets`, `TestNodeTCPEgress` and
  `TestRT_HLanBind_NodeListenOnlyViaIngress`. Those four skip without
  the Node tier's deps, as they did in `make test`, so `make test-node`
  installed them first (below). With the deps, `TestProcessTierHeapCaps`
  ok too.
- `make test-node` on e4dbfa9e (the Node tier: `npm ci` in `e2e/node`,
  the `@tailworks/node` suite, `go test -tags nodetier ./e2e/node/...`):
  ok, JS 11/11 and `e2e/node` ok.
- `go test -race ./hostd/ -run 'TestAdminHeaderCap|TestProbeDrainCap|TestKillInProcessNoAnswer|TestAdminAnswerCap|TestAdminRefused|TestApprovalDeliveryCodes' -count=3`:
  ok.
- Lima `twd-dev` (Linux arm64, Go 1.27.5), the branch copied in by
  `git archive` at b7334102 (the helper code of e4dbfa9e):
  `GOTOOLCHAIN=local go test ./hostd/vm/helper/ -run
  TestCallAnswerBounded` ok (and `-count=3`), and `go test -race
  ./hostd/vm/helper/ -skip TestMakeScratchNeverReusesAFile` ok.
- `make changes-check` on e4dbfa9e: `check-changes: ok (no
  upgrade-relevant paths changed)`, so no `changes/` fragment.
- The issue's `git grep -n 'io.ReadAll(' … | grep -v LimitReader` prints
  nothing.
- On the final head (this file committed): `make lint` ok, `make
  lint-docs` ok and `make test-docs` ok.

First round (e93d9b8c, the merge with origin/master 8322c027, which has
#1105's tagged vet and staticcheck):

- `make lint`: ok. Before #1105 landed, `make lint` on the branch was ok
  too.
- `make test`, started at a 1-minute load average under 16: exit 0
  (5:07). 75 Go packages ok under `-race`, the `TestPanicIsolation` run
  ok, the untagged `e2e/` tests ok (`e2e/compat`, `e2e/multimgmt`), and
  the JS suites 7/7, 11/11, 76/76, 16/16 and 3/3. Before #1105 landed
  (the branch on 4ee630be): exit 0 (4:49).
- `go test -race ./hostd/ -run 'Admin|Approval|Kill|Restart|Health'`: ok,
  24 tests, including `TestWorkerdWrapperKilled`, `TestKillViaHeartbeat`
  and `TestPythonWorkflowSurvivesRestart` (real workerd).
- The first round's new tests with `-count=10` under `-race`: ok.
- twd-dev: `TestCallAnswerBounded` ok (and `-count=3`), and the helper
  package under `-race` ok but for the test skipped below.

Checked to fail without the fix:

- Master's `admin` behaviour behind the new signature (no cap, error
  dropped): `TestAdminAnswerCap` fails. The 64 KiB + 1 and 16 MiB answers
  come back whole at 200, all 16 MiB is read, and `waitHealthy` reports
  healthy. `TestAdminRefused` fails (0, nil). `TestKillInProcessNoAnswer`
  fails ("workerd answered 0", and the over-cap 200 counts as
  confirmed). `TestApprovalDeliveryCodes` fails: `too-long` is decided,
  11 of 12 stay pending, and the log has no `err=`.
- `directClient` without the header bound: `TestAdminHeaderCap` fails
  (`admin` answers 200 with 1 MiB of headers). Without the intercept
  client's bound, or `boundHeaders`', it fails on that client. With
  `boundHeaders` bounding the ingress's transport in place (no copy), it
  fails on the Node ingress.
- The three drains unbounded: `TestProbeDrainCap` fails, all 16 MiB read
  in each of its five calls.
- The refusal quoted by `trimReason`: `TestKillInProcessNoAnswer` fails
  (raw control characters and the key in the error).
- In twd-dev: master's `call` makes `TestCallAnswerBounded` fail (16 MiB
  read for both large answers, raw control characters and all 16 MiB in
  the error). `apiClient` without the header bound: it fails (no error
  for headers of 1 MiB, 1 MiB read). `call`'s transport error wrapped
  whole (`%w`): it fails (32 KiB of quoted header line in the error).

Not run:

- `make e2e-vm`, `make e2e-container` (KVM; they drive `session.call`
  against a real Firecracker). There is no KVM here. The change touches
  only how much of an answer is read and the text of the errors.
- `make e2e-compat`: the runtime wrapper (`hostd/gen`) is unchanged.
- `make e2e-upgrade`: `check-changes` finds nothing upgrade-relevant.
- `make test-pg`, `make e2e-multimgmt`: no mgmt code changed.
- `make cli-docs`: no command, flag or help text changed.
- `TestSharedHostTailscaledUnixListen`, `TestSharedHostVMHelperUnixListen`
  (Node tier): they need Landlock, so they skip on macOS. They test the
  Node app's listen confinement, which this change doesn't touch.

## Found, not fixed

- **Ingress proxies' response headers.** The proxies that pass a
  runtime's answer on to the caller still read its headers up to
  net/http's 10 MiB default: `netd.UnixUpstream` (workerd's ingress), the
  microVM agent's `ingressProxy` (`hostd/vm/agent.go`), the Node ingress
  (`node.go`) and the container port proxy (`containers.go`). A tenant can
  make hostd hold that much for each request in flight to its own app.
  A bound there is a limit users see (an answer with longer headers would
  fail where it passes today), so it needs its own decision and an entry
  in `docs/limits.md`.
- **Refusal text in cron and queue errors.** `invokeCron` quotes up to
  64 KiB of the platform's refusal (`cron.go`) and the queue delivery up
  to 1 MiB (`queues.go`), through `netd.Redact` only. They reach hostd's
  log, whose handler quotes them, and for cron `RunCron`'s error. They
  are bounded, but not clipped or escaped as the kill's now is.
- **Store admin's transport error.** `storeadmin.go` puts net/http's error
  whole into the `store_unavailable` detail it answers. With the header
  bound, that is at most about 64 KiB of a malformed line, escaped by
  `%q`.
- **`helper.TestMakeScratchNeverReusesAFile` in twd-dev.** It fails there
  on origin/master as well. `makeScratch` chowns to `(uid, uid)`, and the
  Lima user is uid 501 with gid 1000, so the change to group 501 is
  `EPERM`. This is the environment, not this change.
- **workerd processes left by `make test`.** Some tests leave workerd
  running after the test exits (issue #1110).
