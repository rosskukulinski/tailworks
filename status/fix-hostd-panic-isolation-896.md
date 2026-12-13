Last update: 2026-12-12 22:45 PT. Panic isolation in tw-hostd (issue #896, audit finding A-01): recover at lock-free per-tenant goroutine roots; everything else still crashes.

# fix-hostd-panic-isolation-896

Issue #896, decision (maintainer, 2026-12-13): option (a). Recover panics
only at goroutine roots in tw-hostd that hold no shared lock and own no
shared `Host` state; log and count each per tenant and workload; a panic in
a goroutine that owns shared `Host` state still crashes the process.

## What's built

- `hostd/panicguard.go` (new): `recoverPanic(role, tenant, workload)` to
  defer at a goroutine root, `guard(role, tenant, workload, f)` for a
  method-value root, `guardHandler(role, ids, next)` for a request handler
  (recovers before net/http does, answers `500 internal` when nothing was
  written, else drops the connection with `http.ErrAbortHandler`). Each
  recovered panic is one `ERROR` log line (`role`, `tenant`, `workload`,
  `panic`, `stack`) and one count of `tw.host.panics`
  (`tw_host_panics_total{tw_tenant_id,tw_workload,tw_role}`), registered
  from `newTelemetry` (`telemetry.go`: one field, one call).
- One line per root (the PR lists each with why it is safe): the tenant
  ingress handler and the instance handlers (host API, egress proxies, the
  Node egress proxy), the egress TCP tunnel splice, container exec pumps,
  the instance supervisors (workerd, Node and microVM waiters, `onExit`,
  `onNodeExit`, `watchRecovery`), OTLP refresh and export, cron runs, queue
  consumer runs and lease extension, path probes.
- Not guarded, on purpose: the host loops, the object and workload state
  machines (deploy, create, join, `awaitNode`, kill, purge), the telemetry
  pipeline loop, the push/operator API, netd's registry join goroutine
  (the FMEA nemesis `TestDataplaneFMEATenantPanic` keeps asserting that
  crash; its comment now says why).
- `hostd/testpanic_hook.go` (`-tags twtestpanic`) and the no-op twin:
  `TW_TEST_PANIC_HOSTD=<tenantID>/<role>` panics in that tenant's role,
  from `guardHandler` and `guard`. Independent of netd's
  `TW_TEST_PANIC_TENANT` hook.
- `hostd/panicguard_test.go` (`twtestpanic`): `TestPanicIsolation`, two
  tenants on one host; tenant B's ingress, host API and supervisor panic in
  turn; B gets `500 internal` / keeps serving / is restarted; tenant A is
  unaffected; the metric and log name B; the host is not fenced and still
  deploys. `make test` runs it (`test-go`, second line).
- `hostd/panicguard_roster_test.go` (no tag): parses `hostd/*.go` and
  asserts the set of guarded `go` statements and handler constructors
  equals an explicit roster, and that named shared-state roots
  (`Start`, `Close`, `heartbeat`, `syncAssignments`, `create`,
  `startNodeLocked`, `awaitNode`, `noteDemand`, `maintainPools`,
  `holdEgress`, `rereport`) have no guard. This is the check for the roots
  that must not recover (a test panicking there would crash the binary).
- `hostd/hostdtest`: `Options.Logger` so a test can read the host's log.
- Docs: `docs/observability.md` row for `tw.host.panics`;
  `docs/errors.md` `internal` now covers hostd; `changes/fix-hostd-panic-isolation-896.md`
  (`kind: fix`); `e2e/observability` expects the counter's `# TYPE` line;
  `Makefile`: the tagged test line in `test-go`, a `go vet -tags twtestpanic`
  line in `lint`.
- `security/LEDGER.md`: no hypothesis row covers this (H11 is the
  vmhelper's uffd panic), so nothing to edit there.

## Tests (commands and results)

All on macOS arm64 (Darwin 27.2), Go 1.27.5, workerd from `make deps`, in the worktree.

```
$ go test -race -count=1 -timeout 10m -tags twtestpanic -run 'TestPanicIsolation' -v ./hostd/
=== RUN   TestPanicIsolation
--- PASS: TestPanicIsolation (4.44s)
PASS
ok  	github.com/rosskukulinski/tailworks/hostd	5.991s

$ go test -race -count=3 -timeout 10m -tags twtestpanic -run 'TestPanicIsolation' ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	9.427s

$ go test -count=1 -run TestPanicGuardRoster ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	0.487s

$ go test -race -count=1 -timeout 25m ./hostd/...        # first run
FAIL	github.com/rosskukulinski/tailworks/hostd	394.686s   # TestEgressMACReplayRefusedByHandler: a bare &instance{} has no workload; instIDs now tolerates it
ok  	github.com/rosskukulinski/tailworks/hostd/bundle	2.032s
ok  	github.com/rosskukulinski/tailworks/hostd/dobucket	1.639s
ok  	github.com/rosskukulinski/tailworks/hostd/fakemgmt	3.707s
ok  	github.com/rosskukulinski/tailworks/hostd/gen	61.505s
ok  	github.com/rosskukulinski/tailworks/hostd/image	15.708s
ok  	github.com/rosskukulinski/tailworks/hostd/mgmtapi	1.233s
ok  	github.com/rosskukulinski/tailworks/hostd/r2	1.271s
ok  	github.com/rosskukulinski/tailworks/hostd/sandbox	1.149s
ok  	github.com/rosskukulinski/tailworks/hostd/vm	6.035s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helper	1.177s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	1.154s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/vzapi	1.171s

$ go test -race -count=1 -timeout 25m ./hostd/           # after the fix
ok  	github.com/rosskukulinski/tailworks/hostd	244.028s

$ go test -count=1 ./docs/ ./deploy/observability/
ok  	github.com/rosskukulinski/tailworks/docs	0.565s
ok  	github.com/rosskukulinski/tailworks/deploy/observability	0.115s

$ go vet -tags e2edataplane ./e2e/dataplane/ && go vet -tags e2eobs ./e2e/observability/ && echo E2E VET OK
E2E VET OK

$ make e2e-observability
PASS
ok  	github.com/rosskukulinski/tailworks/e2e/observability	15.876s

$ make lint                                              # re-run after the last edit
check-secrets-test: ok (11 fixtures)
check-secrets: ok
exit=0
```

Skipped: `make e2e-dataplane` (the FMEA nemesis; only its comment and two
message strings changed, and `go vet -tags e2edataplane` passes) and the
suites that need Docker, KVM or a real tailnet.

## Known gaps / next steps

- A panic in an instance supervisor leaves that instance in whatever state
  the supervisor reached (for example, not restarted); the workload needs a
  redeploy. That is the intended blast radius: one tenant's workload.
- The push/operator API (mgmt → hostd, `tw status`) is still only under
  net/http's own per-connection recover (logged to stderr, not counted): it
  serves no single tenant, so it gets no tenant attribution here.
- No `host_panic` audit kind (the finding suggested one): the decision asked
  for a log line and a metric; an audit kind would be an API enum change.
