# ADR-patched-workerd: Releases ship a patched workerd, used only for replicated (cluster-mode) workloads, built and published by the fork rosskukulinski/tailworks-workerd

**Date:** 2026-12-20
**Status:** Accepted (2026-12-20, issues
[#696](https://github.com/rosskukulinski/tailworks/issues/696) and
[#697](https://github.com/rosskukulinski/tailworks/issues/697), option 2:
ship a patched workerd; 2026-12-21, the maintainer moved the patches into
a fork, [rosskukulinski/tailworks-workerd](https://github.com/rosskukulinski/tailworks-workerd)). Built: the fork, its
build workflow, the pin (`scripts/workerd-cluster.json`), the fetch
(`scripts/workerd-patched.sh`), the binary's place in a release tarball
(`scripts/release.sh`, the notices) and everything hostd does with it
(`status/patched-workerd-696.md`, `internal/workerdcaps`,
`hostd/workerdcluster.go`, `e2e/docluster`).

## Context

- [ADR-056](056-do-replication.md) replicates Durable Object storage with
  workerd's cluster mode, opt-in per host (`tw-hostd -do-bucket`). Two of
  its gaps are workerd behaviour, not tailworks code:
  - **A bucket outage takes the whole workload down** (Gap 1,
    [#696](https://github.com/rosskukulinski/tailworks/issues/696)). About
    11 s into a bucket stall, cluster mode can't keep its lease and exits
    the process (`cli_exit(1)` in the fence). tailworks runs one workerd
    per workload, so the stateless Worker goes down with the objects, which
    breaks ADR-028's promise that stateless Workers keep serving.
  - **A crashed workerd's objects wait about 20 s** (Gap 6,
    [#697](https://github.com/rosskukulinski/tailworks/issues/697)). Every
    process gets a new random node id, so the process hostd restarts in
    0.3 s waits out its dead predecessor's lease (17.7 s measured).
- PR #806 wrote both changes as patches against the pinned workerd tag,
  with workerd unit tests and guarded tailworks e2e tests
  (`docs/design/upstream/`). Each adds an opt-in `ClusterConfig` field
  (`degradeOnLeaseLoss`; `nodeId` / `WORKERD_CLUSTER_NODE_ID`): without the
  setting, a patched workerd behaves as the stock one.
- On 2026-12-19 the issues asked how tailworks gets the change: wait for
  workerd, ship a patched workerd, or take the patches upstream. On
  2026-12-20 the maintainer chose to ship a patched workerd. Nothing is
  posted to the workerd project.
- **How workerd ships today.** `scripts/release.sh` copies `bin/workerd`
  out of the npm platform package `@cloudflare/workerd-<os>-<arch>` at the
  pinned version, checked against `package-lock.json`'s integrity. The
  tarball is what `install.sh` (and `get.sh`, which downloads it) installs,
  and what `scripts/npm-cli-packages.sh` repackages as the npm CLI
  packages: both copy `bin/` whole. `tw up` and `tw dev` find workerd with
  `--workerd`, `$TW_WORKERD`, the install's `bin/`, or `PATH`
  (`cmd/tw/state.go`, `internal/hostdrun` `FindWorkerd`), and pass that one
  path to hostd. Dev machines and PR CI run the npm workerd from
  `node_modules`.
- Two other consumers depend on the exact stock binary: the microVM
  guest image carries the same npm workerd, and hostd refuses a guest whose
  workerd differs from the host's (`hostd/pysnapshot_vm.go`); Pyodide
  snapshots are keyed by the SHA-256 of the workerd that made them
  (`hostd/pysnapshot.go`, [ADR-058](058-python-snapshots.md)).
- A workerd build is heavy: bazel, clang, and V8 from source. A cold build
  of the release configuration takes tens of minutes on a fast Mac and
  hours on a small CI runner.

Not in scope: changing what the patches do (their write-ups in
`docs/design/upstream/` are the design), and anything for workloads that
don't replicate.

## Decision

1. **The patches live in a fork.** [rosskukulinski/tailworks-workerd](https://github.com/rosskukulinski/tailworks-workerd)
   is a fork of workerd. Its branch `patched/v<version>` is workerd's tag
   `v<version>` plus one commit per change, in order: degrade on lease
   loss, then the stable node id. Its default branch, `tailworks`, holds
   no workerd source: only its README (what the patches are, how to
   rebase), the build workflow and `rebase.sh`. The fork's `main` was
   deleted, so nothing syncs upstream's branch and its workflows never
   run. The changes only add opt-in fields; a patched workerd run with a
   config that doesn't set them behaves as the stock one. Their write-ups
   stay in `docs/design/upstream/`.

2. **One extra binary, only for replicated workloads.** Releases keep the
   stock npm `bin/workerd` for everything and add `bin/workerd-cluster`,
   the patched build. hostd runs `bin/workerd-cluster` only for a workload
   it puts in cluster mode (`-do-bucket`, process tier, Durable Objects,
   no pre-cluster objects: `hostd/docluster.go`). Every other workload, the
   microVM guest, the Pyodide snapshot runs and `tw dev` keep running the
   binary Cloudflare built. A Python Worker also keeps the stock binary
   when it replicates, because its Pyodide snapshots are made by and keyed
   to that one; it keeps the stock limits.

3. **Build: the fork's workflow, natively per target.** **Build patched
   workerd** (`.github/workflows/build.yml` on the fork's default branch,
   run by hand with a version and a build number) checks out
   `patched/v<version>` on GitHub's hosted runners for darwin-arm64
   (`macos-latest`), linux-arm64 (`ubuntu-24.04-arm`) and linux-amd64
   (`ubuntu-24.04`), and on each runs workerd's cluster tests
   (`cluster_test`, `cluster-logic_test`, `workerd-cli_test`,
   `workerd-server_test`) and builds `//src/workerd/server:workerd`, both
   with workerd's own release configuration for the target
   (`release_macos_arm64`, `release_linux_arm64`, `release_linux_x64`),
   stripped, with a bazel disk cache kept in the Actions cache. It checks
   each binary: it runs, `--version` names the version's date, both
   changes are in it (the strings decision 5's probe reads), it is for the
   target's OS and arch, and on Linux it needs no glibc newer than
   `install.sh`'s 2.35 (workerd links against a glibc 2.31 sysroot). The
   darwin binary is ad-hoc signed. It then publishes the release
   `v<version>-tw.<n>`: the three binaries (`workerd-cluster-<os>-<arch>`),
   the changes as `git format-patch` output against `v<version>`, a
   `manifest.json` (version, commit, each patch's and each binary's
   SHA-256, each bazel config) and `SHA256SUMS`. A published branch is
   never rewritten; a fix for the same version is a new commit and the
   next build number. Nothing builds workerd in tailworks' CI.

4. **Pin and ship: through the tarball.** `scripts/workerd-cluster.json`
   pins one fork release: its tag, workerd version, commit, targets and
   the SHA-256 of its `SHA256SUMS`. `scripts/workerd-patched.sh`
   downloads a target's binary, the manifest and the patches, checks
   every file against `SHA256SUMS` and the manifest against the pin, and
   puts them in `dist/workerd-cluster/<os>-<arch>/`; it refuses a pin
   whose workerd version isn't `package-lock.json`'s. `--pin <release>`
   writes the pin from a release. `scripts/release.sh` runs it for each
   target and puts the binary into the tarball as `bin/workerd-cluster`,
   with the patches and the manifest in `share/tailworks/workerd-cluster/`.
   It is arch-checked and, on darwin, ad-hoc signed like every other
   binary, and listed in `SHA256SUMS`, which the release key signs.
   `release.json` says `"workerd_cluster": true|false`. A release without
   it fails, unless `TW_RELEASE_WORKERD_CLUSTER=0` (a local tarball; its
   replicated workloads keep the stock limits). `install.sh`, `get.sh`,
   `tw upgrade` and the npm CLI packages carry it with the rest of `bin/`
   and need no change.

5. **hostd uses what the binary has.** `internal/workerdcaps` reads the
   binary for the two changes' names (`degradeOnLeaseLoss`, which is in
   the config schema compiled into workerd, and `WORKERD_CLUSTER_NODE_ID`),
   cached per path, size and modification time. hostd picks, per stock
   workerd: the `-workerd` binary itself if it has both changes (a patched
   build given as `TW_WORKERD`), else a `workerd-cluster` next to it that
   has both and whose `--version` equals the stock one's, else the stock
   binary with neither option. It sets only what the chosen binary has,
   so the npm workerd on dev machines and in PR CI keeps today's
   behaviour, and the e2e tests of the two changes run exactly when the
   workerd under test has them.

6. **What hostd does with each change** (`hostd/workerdcluster.go`):
   - `degradeOnLeaseLoss = true` in the cluster section. A degraded
     workerd stays up, so hostd watches for it: once the cluster port's
     `GET /ready` stops answering 200, it looks in `workerd.log` for the
     degrade line. It then reports the workload's DO storage
     `bucket_unreachable` (its stateless Worker keeps serving), probes the
     bucket through the instance's proxy until it answers, and restarts
     workerd with SIGTERM. That restart counts as neither a crash nor a
     bucket exit (`hostd/restart.go`).
   - A node id per instance, `WORKERD_CLUSTER_NODE_ID` in its
     environment, the same for all of the instance's restarts. It is kept
     in `<workload dir>/cluster-node-id` (0600, next to `do/`), so the
     first instance after a hostd restart takes its predecessor's place
     too. workerd's contract is that a process starts under an id only
     once the last one exited: hostd restarts a workerd only after reaping
     its process group, and reaps what a previous hostd left before it
     starts anything (`hostd/childreap.go`). A blue/green deploy runs two
     instances at once, so an instance whose stored id a live instance
     uses writes a new one.

7. **On a workerd pin bump** the changes must rebase. In the fork,
   `rebase.sh <old> <new>` starts `patched/v<new>` at the new tag and
   cherry-picks the old branch's commits; the maintainer resolves any
   conflict, runs the cluster tests, pushes the branch and the tag, and
   runs the build workflow. The bump PR pins the new release
   (`scripts/workerd-patched.sh --pin`) and is done when `make
   e2e-do-cluster` passes with `TW_WORKERD` set to it (the
   `TestUpstream*` tests and the hostd outage and crash assertions run
   then) and with the stock workerd. Until the pin moves, `make release`
   refuses to run. `docs/RELEASING.md` says so next to the workerd bump.
   The first rebase, v1.20261208.1 to v1.20261217.1, met workerd's new
   `--multithreaded` mode, where worker threads run Durable Objects that
   the coordinator's loop can't stop: with worker threads, a node that
   loses its lease exits as before. tailworks doesn't run that mode.

8. **License and notices.** workerd is Apache-2.0, and so is the modified
   build. `scripts/third-party-notices.mjs` adds to `THIRD_PARTY_NOTICES`
   that `bin/workerd-cluster` is workerd modified by the tailworks
   authors, built from the release's source with the patches in
   `share/tailworks/workerd-cluster/`, each of which states its change
   (Apache-2.0 §4(b)), and that its source is the fork's
   `patched/v<version>` branch. `scripts/check-release-notices.sh` fails a
   tarball whose `bin/workerd-cluster` lacks that paragraph or its patches.

## Alternatives considered

- **One patched workerd for everything hostd runs.** One binary, no
  selection logic, and the same workerd for every workload. But every
  workload would run a build tailworks made instead of the one Cloudflare
  released and tested, to fix something only `-do-bucket` hosts need. The
  microVM guest would need the same build (hostd refuses a guest whose
  workerd differs from the host's), so the guest image and its notices
  would change too; every Pyodide snapshot would be keyed to it; `tw dev`
  would need it or drift from production; and a target without a build
  could not be released at all. The chosen split costs a second binary of
  the same size in each tarball and npm package, and lets a target ship
  without it.
- **Wait for an equivalent change in a workerd release.** Nothing to build
  or rebase, but no date, and the limits stay. The issues recommended it;
  the maintainer chose not to wait.
- **Take the patches upstream.** Ruled out for agents: nothing is posted
  to the workerd project. If an equivalent change lands upstream, the
  patch for it is dropped and decision 5's probe finds it in the stock
  binary.
- **Split each replicated workload into two workerd processes** (the
  stateless Worker in one, the Durable Objects in another, joined by a
  service binding). It fixes #696 without patching workerd, but doubles
  the processes per workload, moves every DO binding across a process
  boundary, and does nothing for #697. The maintainer chose the workerd
  change for #696 earlier.
- **A separate npm package of our own for the patched workerd.** It would
  keep the CLI packages' size down, but adds a package to publish, sign
  and version-match, for a binary that only `-do-bucket` hosts use. The
  tarball is already what every install path carries.
- **Keep the patches as `.patch` files in this repository** and build
  them with a script here (this ADR's first version). It kept tailworks
  self-contained, but a rebase meant applying, fixing and regenerating
  `git format-patch` output, reviewed as diffs of diffs, and the release
  needed a native workerd build per target in tailworks' own release
  workflow, including an x86-64 Linux builder it doesn't have. The fork
  rebases with plain git and builds on the hosted runners of a repository
  whose only job is that build.
- **Build in PR CI.** It would catch a patch that no longer applies on
  every PR, but a cold workerd build on a hosted runner takes hours. A
  patch can only stop applying when the pin moves, so the pin bump runs
  the build (decision 7).

## Consequences and residual risks

- **tailworks owns a workerd build.** A V8 or workerd security fix needs
  a fork release along with the pin bump; a release whose
  `workerd-cluster` lags the pin is refused by `release.sh` (the pin must
  name `package-lock.json`'s workerd), and hostd ignores one whose version differs from
  `bin/workerd`. The build's V8 and settings are workerd's release
  configuration, but it is not the binary Cloudflare tested; only
  replicated workloads run it.
- **Size.** Each tarball and npm CLI package with the build carries a
  second workerd binary.
- **Build trust.** The binary is built on GitHub's hosted runners from
  the public fork, at a commit the pin names; the pin holds the SHA-256 of
  the release's `SHA256SUMS`, so a release that changes after it was
  pinned is refused, and each tarball's own signed `SHA256SUMS` lists the
  binary. The build is not bit-for-bit reproducible across machines, so a
  verifier rebuilds and compares behaviour, not bytes.
- **A second repository.** The fork has its own branches, workflow and
  releases to keep. Its default branch is the only place its workflow and
  rebase notes live; the patch branches carry workerd's own workflows,
  which never run there (none triggers on a `patched/*` push).
- **Rebase per bump.** The patches touch workerd's cluster code, which
  moves often (the first rebase met the `--multithreaded` refactor). A
  bump that can't rebase blocks the bump or ships without the patched
  binary for that release; the stock behaviour is the fallback, not a
  failure.
- **Detection of a degraded workerd** relies on its log line and its
  `/ready`. A workerd that degrades and whose log rotates the line away
  within a second isn't noticed; its Durable Objects keep failing until
  the next crash or deploy. The `/ready` 503 alone isn't enough, since a
  starting or draining node answers it too.
- **Node ids.** Two processes under one id can serve stale reads until
  the earlier one's next renewal; its writes still can't be acknowledged
  (the patch's contract). hostd's reaping keeps them from running at once;
  a workerd that survived a hostd crash and was not in its ledger is the
  residual case.
- **An orphaned workerd lingers.** When tw-hostd dies and leaves a
  replicated workload's workerd running, that workerd loses the bucket
  (its proxy was in tw-hostd) and leaves the cluster as before, but now
  stays up without its Durable Objects instead of exiting. Nothing reaches
  it without tw-hostd, and a restarted tw-hostd kills it before starting
  anything (`hostd/childreap.go`); until then it holds its memory. The
  safety argument is unchanged: it serves no object once it left.
- **Python Workers** that replicate keep the stock limits (decision 2).
- What would change the verdict: workerd gaining either change upstream
  (drop that patch), or a second reason to patch workerd for every
  workload (then one binary may be simpler).
