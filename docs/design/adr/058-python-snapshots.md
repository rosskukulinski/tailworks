# ADR-058: Pyodide memory snapshots (amends ADR-055)

**Date:** 2026-12-10
**Status:** Accepted 2026-12-10 (issue #426). Amends
[ADR-055](055-python-workers.md), whose consequences said no memory
snapshots are written. Decisions 1 to 5 are built. Decision 6 (dedicated
snapshots) is built by the amendment below (2026-12-10,
[#768](https://github.com/rosskukulinski/tailworks/issues/768)), which
replaces decision 3 for apps that select dedicated snapshots.

## Context

- ADR-055 runs a Python Worker in `tenant-py`, a Pyodide worker behind a
  generated JavaScript front. Every workerd start loads Pyodide from the
  pinned bundle, then runs the app's imports. ADR-055 said: "No memory
  snapshots are written: the sandbox gives workerd no writable place
  outside its instance for them."
- Cloudflare restores Python Workers from a memory snapshot, a copy of
  Pyodide's WebAssembly linear memory. The pinned workerd (1.20261208.1)
  has the switches: `--python-snapshot-dir <dir>` with
  `--python-save-snapshot`, `--python-save-baseline-snapshot` or
  `--python-load-snapshot <name>`. Behaviour verified on that binary:
  - There are two kinds. A **baseline** snapshot is taken after Pyodide and
    its standard imports are set up, before the app's files are mounted. A
    **dedicated** snapshot is taken after the app's top level has run, so
    it holds the app's imported modules and globals.
  - Which kind a worker saves and accepts follows the
    `python_dedicated_snapshot` flag, which is on by default from
    compatibility date 2025-10-16 (`disable_python_dedicated_snapshot` turns
    it off). The save switch only says "save". A worker in dedicated mode
    refuses a baseline snapshot at start-up ("Received non-dedicated
    snapshot but compat flag for dedicated snapshots is enabled"), and the
    reverse is also refused. The flag does nothing else. With no snapshot,
    a worker starts the same either way: 1522 ms against 1572 ms for the
    FastAPI app below, which is within the run-to-run noise.
  - `workerd test` with the save switch writes `snapshot.bin` and exits.
    `serve` writes it and keeps serving. Loading needs the directory and
    the name. The directory can be read-only.
  - The load switch applies to every Python worker in the process.
  - Bytes are deterministic. A baseline depends only on the workerd build,
    the Pyodide version and the compatibility date and flags. Two different
    apps, and a config whose main module is empty, produce the same SHA-256.
    So do repeated runs, and darwin-arm64 against linux-arm64. A baseline
    for another compatibility date differs even when the Pyodide version is
    the same. Dedicated snapshots of the same code are deterministic too.
  - A baseline holds no app code. A dedicated one does: the FastAPI app's
    strings are in it.
  - **workerd checks neither who a snapshot belongs to nor its integrity.**
    A workload loading another workload's dedicated snapshot (same
    packages) served the other workload's code: B's workerd answered with
    A's "Hello world!". Loading a snapshot with altered bytes served the
    altered string. A snapshot whose shared libraries aren't in the bundle
    fails to start ("Could not find … in user bundle").
- Sizes: a baseline is 25 MB (Pyodide 0.28.2) or 31 MB (314.0.6). The
  dedicated snapshots measured were 25 MB (hello), 44 MB (FastAPI) and
  36 MB (Django).

## Measurements

The apps are three of Cloudflare's python-workers-examples from the
compatibility suite (e2e/compat), with packages vendored by
`uv run pywrangler sync`:

- `hello`: no packages, date 2025-11-02.
- `fastapi`: FastAPI, Jinja2 and pydantic-core, date 2025-11-02.
- `django`: date 2026-07-29.

Cold start is the time from starting workerd (or the VM) to the first
successful response. RSS is workerd's resident set after the first
requests. Each figure is the median of 10 runs (7 in a microVM), and the
load average is noted. The tools are `scripts/pysnap-bench/` (process tier)
and `hostd/vm:TestPySnapBench` (microVM). In every table the three columns
are: no snapshot / baseline / dedicated.

**Process tier.** workerd runs directly on the Python worker, with the
pinned bundles and no hostd front.

| App | macOS arm64 laptop, load 2.6–3.8: cold start (ms) | RSS (MiB) | Linux arm64 (Lima VM, 8 vCPU), load < 2: cold start (ms) | RSS (MiB) |
|---|---|---|---|---|
| hello | 787 / 174 / 129 | 250 / 248 / 213 | 888 / 207 / 155 | 225 / 216 / 194 |
| fastapi | 1477 / 895 / 195 | 341 / 338 / 348 | 1664 / 1105 / 246 | 273 / 276 / 264 |
| django | 1478 / 896 / 260 | 456 / 481 / 401 | 1548 / 944 / 271 | 307 / 336 / 290 |

**microVM tier.** The guest image was built from this branch (workerd
1.20261208.1, pinned bundles in the image). The VM is the default size.
The app dir carries the snapshot, and the guest workerd loads it from
there. The time is `Boot()` (VM start to workerd healthy, which includes
Pyodide's start-up) plus the first Python request.

| App | vz (macOS), cold boots: cold start (ms) | guest workerd RSS (MiB) | Firecracker arm64 (nested KVM in Lima), mostly warm-pool loads: cold start (ms) | Bundle delivery to a pool VM (ms) |
|---|---|---|---|---|
| hello | 1386 / 688 / 628 | 192 / 191 / 183 | 1604 / 871 / 796 | 2 / 189 / 186 |
| fastapi | 2162 / 1604 / 787 | 240 / 249 / 258 | 2702 / 2171 / 1288 | 69 / 203 / 320 |
| django | 2308 / 1732 / 958 | 275 / 284 / 287 | 2709 / 2522 / 2212¹ | 183 / 355 / 413 |

¹ 6 of the 7 dedicated Django runs were cold boots, not pool loads, so the
three Django figures aren't like for like.

**Firecracker on amd64 was not measured.** The amd64 KVM test host was
stopped, and this work didn't start it. The arm64 Firecracker figures run
under nested virtualization, which makes them slower than bare metal.

**With decision 5 built, through hostd on vz.** This measures
`e2e/vm:TestE2EVMPython`: a Python Worker with a Durable Object, from
`tw deploy` to the workload being active, then the first request. It ran
7 alternating rounds on the same guest image, each time once with the
image's own manifest and once with a copy whose manifest names another
workerd build (so hostd sends no snapshot). The load average was 17 to 31.

| | Deploy to active, median | First request, median |
|---|---|---|
| Baseline sent (same build) | 3.02 s | 56 ms |
| No snapshot (other build) | 3.53 s | 60 ms |

Within each round, the snapshot was faster by a median of 0.8 s (0.5 to
1.6 s).

What the numbers say:

- **A baseline saves about 0.6 s on the process tier**, whatever the app:
  580 to 620 ms on the laptop. It costs no tenant data.
- **A dedicated snapshot saves the app's imports too.** On the process
  tier that is a further 0.05 s (hello) to 0.7 s (FastAPI, Django). It
  brings a package-heavy app to about 0.2 s, against 1.5 s with no
  snapshot.
- **In a microVM the savings are larger**, because Pyodide's start-up is
  slower in a small guest. On vz, a baseline saves 0.6 s and a dedicated
  snapshot 0.8 to 1.4 s. To a warm-pool VM, the snapshot travels in the
  load bundle, which adds 0.1 to 0.2 s under nested virtualization.
- **Neither reduces RSS much.** The restored memory is the same memory,
  and the file itself is released after the load.

## Decision

1. **Baseline snapshots on the process tier, produced by hostd.** The
   first time an instance needs a baseline for its key, hostd produces it.
   The key is the workerd binary's SHA-256 plus the producer config (the
   compatibility date and flags). Production is a one-off `workerd test`
   run under the host's process sandbox (Seatbelt or Landlock):
   - It runs only platform-written config: one Python worker with
     tenant-py's date and flags, and an empty main module
     (`gen.PythonBaselineConfig`). No tenant code is involved.
   - It may write only its own temporary work dir, reads the pinned
     bundles and its own binary, and has no network.
   - The output must be a whole baseline snapshot: the magic number, a
     metadata type of `baseline`, and memory that ends on a 64 KiB page.
     hostd then records its SHA-256 and renames the directory into
     `<pyodide dir>/snapshots/<key>/`.
   - It takes about a second, once per host and key. Two processes that
     share the directory (tw dev's per-user cache) race safely through the
     rename.

   `tw deploy` doesn't produce snapshots, because the host would have to
   trust bytes the client made. The guest image doesn't carry them either,
   because the key includes the app's compatibility date.
2. **Verified before every load, read-only to the serving workerd.**
   Before an instance starts, hostd checks the snapshot against the digest
   it recorded. If the check fails, hostd produces the snapshot again (it
   comes out byte-identical), so an altered snapshot is never loaded.
   tenant-py's workerd gets `--python-snapshot-dir <dir>
   --python-load-snapshot snapshot.bin`. The directory is under the Pyodide
   dir, which its sandbox already has read-only (ADR-055 decision 5), so
   the serving workerd's sandbox gains nothing. A test checks that the
   serving workerd can read the snapshot but can't write in its directory.
   If anything goes wrong, the instance starts without a snapshot, as
   before.
3. **tenant-py runs with `disable_python_dedicated_snapshot`** (amended: only when it has no dedicated snapshot; see the amendment).
   hostd drops `python_dedicated_snapshot` if the app sets it. Without
   this, every app dated 2025-10-16 or later would refuse the baseline, and
   that is most of them, including the examples. The flag only selects the
   snapshot type (see Context), so an app behaves as it did before.
4. **One baseline is shared by every workload on the host with the same
   key.** It holds no tenant code or data:
   - It is produced from a config with no tenant code.
   - It is collected before any app file is mounted.
   - A test deploys an app with a unique marker string and checks that the
     marker isn't in the snapshot.

   A workerd bump changes the key. Redeploying an app doesn't, so nothing
   needs invalidating. Old keys' directories (25 to 31 MB each) aren't
   removed yet.
5. **The microVM tier gets the same baseline, in the VM's bundle.**
   (Decided on #426: option (a) of the three below.)
   - **Making it.** For a Python app on the microVM tier, hostd produces
     the baseline on the host as in decisions 1 and 2. To do that, a
     microVM host also fetches the pinned Pyodide bundles once.
   - **Sending it.** hostd puts it in the instance dir, which becomes the
     VM's bundle: the config drive of a cold boot, or the load sent to a
     warm-pool or restored VM. It goes in as `pysnap/snapshot.bin`,
     hard-linked where it can be. Its SHA-256 goes in the guest config
     (`GuestConfig` / `Load.PySnapshotSHA256`).
   - **Checking it.** Before it starts workerd, guestd hashes the file and
     adds `--python-snapshot-dir … --python-load-snapshot snapshot.bin`
     only on a match. On a mismatch it removes the file and starts workerd
     without it. The result is kept for workerd restarts.
   - **Only for the same workerd build.** A snapshot only fits the build
     that made it, so hostd sends one only when its own workerd is the
     guest image's (`manifest.json`). That means the same binary
     (`workerd_sha256`), or both the pinned release: the manifest's
     `workerd_version` is the pin, and the host's `workerd --version`
     prints the pin's date. A macOS host's workerd is a darwin binary of
     the same release, and snapshot bytes are the same across platforms.
     For any other build, or any failure, the VM starts without a
     snapshot, as before.
   - **Cost.** 25 to 31 MB more in each Python VM's bundle, held in guest
     tmpfs while the VM runs.
   - **Warm pool and restores.** Unchanged: they start workerd before an
     app is assigned, and the snapshot arrives with the app's load.

   Tests: `hostd:TestGuestPySnapshot` covers a matching build (the bundle
   carries the snapshot and its digest) and a mismatched one (nothing is
   sent). `hostd:TestGuestWorkerdMismatch` covers the match rule.
   `guest/tw-guestd:TestPySnapshotArgs` covers guestd's check.
   `e2e/vm:TestE2EVMPython` requires the guest's Worker to report a
   restored baseline.

   The options that were weighed:
   - **(a) Ship the host-produced baseline in the VM's bundle.** Measured:
     it saves 0.5 to 0.7 s for 0.1 to 0.2 s of delivery to a pool VM.
     Chosen.
   - **(b) Bake baselines into the guest image** for a fixed set of keys.
     The key includes the app's compatibility date, so most apps would miss.
   - **(c) A second, read-only drive of snapshots.** This is a new device on
     both backends, which ADR-055 decision 9 rejected for the bundles.
6. **Dedicated snapshots: yes** (built by the amendment below,
   [#768](https://github.com/rosskukulinski/tailworks/issues/768)). They
   give the biggest gain: FastAPI starts in about 0.2 s instead of 1.5 s on
   the process tier, and in 0.8 s instead of 2.2 s on vz. But each one is
   the app's state:
   - It holds the app's code, plus anything its top level computed or read.
   - workerd will load any workload's dedicated snapshot into any other
     worker whose packages match, and then run that workload's code.
   - workerd doesn't check the bytes.

   The decided design:
   - **Production:** hostd produces it at deploy, per workload and
     deployment. It runs the app's top level, under the sandbox with only
     an output dir writable and no network, and with the deployment's real
     bindings, because a top level that reads `env` would otherwise capture
     the wrong values.
   - **Storage:** in the workload's own state directory, next to its DO
     storage, never under the shared Pyodide dir.
   - **Binding:** its digest is recorded together with the workload, the
     deployment, the bundle digest and the workerd build, and checked
     before every load.
   - **Access:** it is read-only to that workload's serving workerd, which
     needs one more read-only path in its sandbox.
   - **Lifetime:** it is deleted when the deployment is replaced.
   - **microVM tier:** it rides in the VM's bundle, like the baseline.
   - **Test:** one workload's instance refuses another's snapshot, both by
     path and by digest binding.
   - **Default:** on when the app's compatibility date or flags select
     dedicated snapshots. That restores Cloudflare's behaviour of running
     the top level once, at deploy.

   The costs:
   - **Deploy time:** about 1 to 2 s more.
   - **Disk:** one snapshot of 25 to 45 MB per live deployment.
   - **Failures:** an app whose top level needs the network would fail to
     produce a snapshot and fall back to the baseline.

   Before #768, decision 3 applied to every app, so the top level of apps
   that select dedicated snapshots ran at every cold start. Now it runs
   once per deployment and host.

## Consequences

- A Python Worker's cold start drops by about 0.6 s on the process tier
  (macOS, Linux, `tw dev`), and in a microVM whose guest image has the
  host's workerd build. The first instance of a new key on a host pays
  about a second to produce the baseline.
- A microVM host fetches the pinned Pyodide bundles once (about 53 MB),
  as a process-tier host does. A Python VM's bundle grows by the snapshot
  (25 to 31 MB).
- `<pyodide dir>/snapshots/` grows by one 25 to 31 MB directory per
  workerd build and compatibility date/flags combination in use.
- tenant-py's compatibility flags include
  `disable_python_dedicated_snapshot` only when it has no dedicated
  snapshot (amendment below).

## Alternatives considered

- **Let the serving workerd save its own snapshot** (`serve` with the save
  switch). It would need a writable path in the serving sandbox, and the
  snapshot would be produced by a process running tenant code. Rejected.
- **`tw deploy` produces the snapshot and uploads it.** The host can't
  verify bytes a client made, and a baseline doesn't need the client.
  Rejected.
- **Pin baseline digests in the repository**, as with the Pyodide bundles.
  The bytes are deterministic, so this would work. But the key includes
  every compatibility date in use, so the pins can't be listed ahead.
  Possible later for the common dates.

## Amendment (2026-12-10, #768): dedicated snapshots

Decision 6 is built as designed. Decision 3 now applies only when a
deployment has no dedicated snapshot.

### Decisions

1. **When an app gets one.** Dedicated snapshots are on when the app's date
   or flags select them, as on Cloudflare: the `python_dedicated_snapshot`
   flag, or a compatibility date from 2025-10-16 without
   `disable_python_dedicated_snapshot` (`gen.PythonWantsDedicated`).
   hostd also checks the type of the snapshot workerd wrote. For those
   apps, tenant-py runs with the app's own flags (`gen.Options.PyDedicated`)
   instead of the forced `disable_python_dedicated_snapshot`. An app that
   opts out, or is dated earlier, keeps the baseline.
2. **Made by hostd, at the deployment's first start on a host.** hostd
   generates the deployment's own config for a run that serves nothing
   (`gen.Options.SnapshotRun`: no listening socket, DO storage on a scratch
   dir, no cluster) and runs `workerd test --python-save-snapshot` on it.
   - **Sandbox:** the same as a serving workerd's. Only the run's work dir
     (in hostd's run dir) is writable. It reads the Pyodide bundles and its
     binary, has no network, and under Landlock has no unix sockets
     (`instance.snapshotRun`).
   - **Cost:** the deployment's first start waits for the run, about a
     second.
   - **Not at upload:** a deployment that moves to another host makes its
     snapshot there. Every host makes its own, so no host trusts bytes from
     another.
3. **What the top level can reach at deploy.** The run has the app's real
   bindings, vars and secrets. workerd refuses I/O in global scope ("Disallowed
   operation called within global scope": no `fetch()`, `connect()`, timers
   or binding calls). That is Cloudflare's rule for the same code, so the
   top level can read `env` values and compute, and nothing else.
   - **Verified on the pinned workerd:** a top-level `env.GREETING` read
     works and its value is in the snapshot. A top-level `fetch()` through
     `run_sync` is refused.
   - **Failures:** a top level that fails, or keeps a JavaScript object in
     a global ("Can't serialize top-level variable"), fails the run. The
     deployment then starts in baseline mode and the reason is logged. The
     same top level would have failed at a cold start anyway.
4. **Stored per workload and deployment, bound, checked.** The snapshot
   lives in `<tenant>/workloads/<name>/pysnap/<deployment>/`, with a
   `meta.json` written by hostd. The meta records the tenant, workload,
   deployment, `gen.Result.PyDigest`, the workerd binary's SHA-256 and the
   snapshot's SHA-256.
   - `PyDigest` hashes tenant-py's definition (flags, bindings, vars,
     secrets) and its modules. It is the same for the serving config on
     either tier and for the run's config (`hostd/gen:TestPythonDedicatedConfig`).
     A rotated secret or changed code makes a new snapshot.
   - All of it is checked before every start. One that doesn't match is
     removed and made again, never loaded. If the serving config's
     `PyDigest` differs from the snapshot's, the instance starts without
     it.
5. **Read-only to that workload only.** The serving workerd's sandbox gains
   one read-only tree, its deployment's snapshot dir
   (`instance.pyReadOnly`). No write rule is added. Another workload's
   sandbox can't read it, because the data dir is denied.
6. **Lifetime.** A new deployment's snapshot replaces the workload's older
   ones, and `undeploy` removes them (it's a cache). An app that stops
   selecting dedicated snapshots has them removed at its next start.
7. **microVM tier.** The snapshot rides in the VM's bundle like the
   baseline (decision 5), with its SHA-256 for guestd. It is made on the
   host only when the guest image has the host's workerd build; otherwise
   the VM starts without a snapshot.
8. **`tw dev` uses the baseline**, like `wrangler dev`: every reload is a
   new deployment and would pay for the run.

### Tests

`hostd:TestPythonDedicatedSnapshot` covers the following:

- A Worker on 2025-11-02 restores its dedicated snapshot, with its
  top-level global and an `env` value it read.
- The snapshot is in its workload's dir. Its workerd can read it but not
  write it; another workload's can't read it.
- With workload A's snapshot and meta copied into workload B's place, B
  runs B's code from a fresh snapshot (it can't load A's).
- An altered snapshot is never loaded; it's made again.
- A redeploy leaves only the new deployment's snapshot, and an undeploy
  (a move to another host) removes it.
- An app with a Python class that has a node (ADR-059: `_tw_kill` hooks,
  `disable_ctx_exports`) restores its dedicated snapshot too.

Other tests:

- `hostd/gen:TestPythonDedicatedConfig` covers the flags, the run's
  config and `PyDigest`.
- `e2e/vm:TestE2EVMPython` covers the microVM tier: a dedicated snapshot
  on Python 3.13 and 3.14, the baseline for an app that opts out, none for
  a guest image of another build. `TestE2EVMPythonDONode` and
  `TestE2EVMPythonWorkflows` pass with dedicated snapshots.

### Measurements

The app is the FastAPI example through hostd, sandboxed, reached from a
tailnet client. Each figure is the median of 5. "Deploy" is from
`tw deploy` to the first response, which includes making the snapshot.
"Restart" is from a hostd restart to the first response: a new workerd
(or VM) with the snapshot already made.

| | Deploy | Restart |
|---|---|---|
| Process tier (macOS, Seatbelt, load average 10 to 15), dedicated | 2.14 s | 0.41 s |
| Process tier (macOS, Seatbelt, load average 10 to 15), baseline (opted out) | 1.13 s | 1.09 s |
| vz microVM (load average 12 to 21), dedicated | 3.35 s | 1.68 s |
| vz microVM (load average 12 to 21), baseline (opted out) | 2.40 s | 2.25 s |

- **Deploy is slower.** The deployment's first start pays about a second
  for the run.
- **Every later cold start is faster.** The process tier saves about
  0.7 s over the baseline (and about 1.1 s over no snapshot, from the
  tables above). A microVM saves about 0.6 s.
- **Noise.** The host was shared and loaded; an earlier process-tier run
  at load average 20 gave 3.29 s / 0.65 s (dedicated) and 2.15 s / 1.84 s
  (baseline).

