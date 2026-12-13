Last update: 2026-12-12 19:10 PT. Fix built and verified on Linux (Lima VM) and macOS; PR opened.

# fix-socket-scan-960

Issue #960 (December 2026 audit, processes workstream, tracking #855):
`procsb.ScanHostSockets` listed the system tailscaled's and the
container engines' sockets but not the root microVM helper's
`/run/tailworks/vmhelper.sock`, so `sharedHostCheck` (hostd), `tw tenant
add` and `tw doctor`'s `host_sockets` row never accounted for it. This is
the detection half of ledger row `H-vmhelper-tenant-reach` (fixed in #958:
the helper refuses a sandboxed peer whatever its uid).

## What changed

- `internal/procsb/risky_linux.go`: the scan is split into `scanSockets(root)`
  (every path looked up below `root`: `/` in production, a fixture tree in
  tests) and the group scan. `vmhelperSocket` (`/run/tailworks/vmhelper.sock`,
  the same value as `helperapi.DefaultSocket`; procsb doesn't import it,
  the test checks the two agree) is scanned like the others and reported
  as `HostSockets.VMHelper` with its mode in `VMHelperMode`.
- `internal/procsb/procsb.go`: the two fields; `Empty` counts them;
  `ViaUnix()` describes the sockets a workload could use only through
  AF_UNIX (tailscaled's "the host's tailnet identity", the helper's "the
  root microVM helper, mode 0666"), the one string every caller prints.
- `hostd/workload.go`: `sharedHostCheck` switches on `hs.ViaUnix()` where
  it switched on `hs.Tailscaled` (the two soft cases: sandbox not
  Landlock+seccomp, or a Node app in `listen: "unix"` mode); the message
  names both sockets. Hard (container engines) unchanged.
- `cmd/tw/doctor_sockets.go` (new): `hostSocketsReport(hs, exposed)` is
  the `host_sockets` verdict (info while workloads are denied AF_UNIX,
  warn with the reason otherwise; the helper's socket gets no "dedicated
  user" fix because the helper allows hostd's uid by design) and
  `hostSocketsFact` puts "tailscaled.sock, vmhelper.sock reachable" on the
  summary line. `doctor_sandbox.go`'s `doctorHostSockets` now only scans
  and calls it; `doctor_render.go` registers the fact.
- `cmd/tw/tenant.go`: `tw tenant add`'s refusal uses `ViaUnix()` too.
- Docs: `docs/security-model.md` (new bullet, `host_sockets` paragraph),
  `docs/troubleshooting.md`, `docs/node-tier.md` (also fixes its stale
  pointer to INSTALL.md). Release note `changes/fix-socket-scan-960.md`
  (kind security, no upgrade kinds).
- Tests: `procsb.TestScanHostSocketsFindsVmhelper` (linux; a real listener
  at `<tmp>/run/tailworks/vmhelper.sock`, mode 0666, then next to a
  tailscaled socket, then mode 0444 and a regular file: not listed),
  `procsb.TestHostSocketsViaUnix` (every OS), `cmd/tw
  TestDoctorHostSocketsNamesVMHelper` (fixture scans through the report
  and the summary renderer), `hostd TestSharedHostVMHelperSandboxed` and
  `TestSharedHostVMHelperUnixListen` (mirrors of the tailscaled ones;
  Landlock, workerd and the Node deps needed). `cli_test.go`'s doctor
  expectation uses `ViaUnix()`.

## Decisions

- The helper's socket is a soft socket (like tailscaled's), not Hard: it is
  not root-equivalent for hostd (the helper bounds every request), and a
  dedicated user can't avoid it (the helper must allow hostd's uid), so the
  only thing that keeps a workload off it is the sandbox. Treating it as
  Hard would have made every microVM-tier host unshareable.
- Behaviour change for operators: a host with the microVM tier set up and
  no Landlock sandbox, or with a unix-listening Node app, now serves one
  tenant's process-tier workloads only (before, only when tailscaled's
  socket was also reachable). The release note says so.
- Not scanned: a helper socket at a custom `TW_VM_HELPER` path. `tw doctor`
  and `tw tenant add` run outside hostd's environment and the other paths
  in the scan are fixed too; the default is what `tw host setup --microvm`
  installs.
- No `security/LEDGER.md` row: the issue didn't ask for one and the file is
  the one every security PR appends to. The lead can add a line under
  `H-vmhelper-tenant-reach` when landing.

## Commands run and results

Before the fix (tests written first) both new packages failed to build:
`undefined: scanSockets`, `unknown field VMHelper`, `undefined:
hostSocketsReport`.

After the fix, macOS (this Mac, Go 1.27.5):

- `gofmt -l internal/procsb cmd/tw hostd e2e/cliflow`: clean. `go build ./...`: ok.
- `go test -count=1 ./internal/procsb/ ./cmd/tw/ -run 'HostSocketsViaUnix|DoctorHostSocketsNamesVMHelper|TestDoctorSummary|TestDoctorChecksHaveGroups'`: `ok internal/procsb 0.114s`, `ok cmd/tw 0.410s`.
- `go test -count=1 ./docs/`: ok. `go test -count=1 ./cmd/tw -run TestCLIReferenceUpToDate`: ok (no help text changed).
- `go test -count=1 -v ./hostd/ -run TestSharedHost`: all 7 skip (needs Landlock, or workerd under node_modules; the worktree has no `make deps`).
- `GOOS=linux GOARCH=arm64 go vet ./internal/procsb/ ./cmd/tw/ ./hostd/` and `GOARCH=amd64`: ok. `GOOS=linux go vet -tags e2e ./e2e/cliflow/`: ok.

Lima VM `twd-dev` (Ubuntu, kernel 6.8.0-155-generic, Go 1.27.5, Landlock
ABI 4, non-root uid; tree copied in with `git archive`):

- `GOTOOLCHAIN=local go test -count=1 ./internal/procsb/... ./cmd/tw/... -run "Socket|Doctor|Shared"`: `ok internal/procsb 0.022s`, `ok cmd/tw 0.651s`; with `-v`: `TestScanHostSocketsFindsVmhelper`, `TestHostSocketsViaUnix`, `TestDoctorHostSocketsNamesVMHelper` PASS (not skipped).
- After `npm ci`, `js-build` and `cd e2e/node && npm ci` in the VM copy
  (the fresh tree had no workerd, no `dist/`, no Node-tier deps):
  `go test -count=1 -v ./hostd/ -run TestSharedHost`:
  **`TestSharedHostVMHelperSandboxed` PASS** (1.54s: tenant B runs, its
  workerd profile gets EPERM on the stubbed socket path), and
  `TestSharedHostWithoutSandbox`, `TestSharedHostRiskySockets`,
  `TestSharedHostTailscaledNoSandbox`, `TestSharedHostTailscaledSandboxed`
  PASS. `TestSharedHostVMHelperUnixListen` **and the pre-existing**
  `TestSharedHostTailscaledUnixListen` FAIL identically, before the check
  under test: `deploy nodeprobe failed: node app did not answer /:` (30 s;
  tenant A's unix-listening Node app doesn't come up in this VM, Node
  v24.22.2). An environment limit of the VM, not this branch: the
  refusal string the new test expects is pinned by
  `TestHostSocketsViaUnix` and `TestDoctorHostSocketsNamesVMHelper`, and
  `make test-node` is opt-in (CI's `make test` skips both UnixListen tests
  for lack of `e2e/node/node_modules`).

Lint: `make lint` (once, at the end): `check-secrets: ok`, exit 0.

Merged `origin/master` (57cb41f9, five PRs landed meanwhile; overlap only
in `docs/node-tier.md` and `docs/troubleshooting.md`, no conflicts) before
the PR, then on the merged tree: `go build ./...`, `go test ./internal/procsb/
./docs/`, `go test ./cmd/tw/ -run 'TestDoctor|TestCLIReferenceUpToDate'`,
`GOOS=linux go vet` of the touched packages and `make lint-docs`: all ok.

Not run: `make e2e-vm` (no KVM host at hand); the full `make test` runs in
CI only (other suites were occupying this machine).
