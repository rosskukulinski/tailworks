Last update: 2026-12-20 19:30 PT. #696/#697: tailworks ships a patched workerd for replicated workloads (ADR-patched-workerd); release.yml wiring is a follow-up.

# Patched workerd for cluster mode (#696, #697)

The maintainer chose option 2 on both issues (2026-12-20): ship a patched
workerd built from the pinned tag plus `docs/design/upstream/*.patch`.
Earlier work: PR #806, `status/workerd-cluster-upstream-696.md`.

## What this branch adds

- **ADR-patched-workerd** (`docs/design/adr/patched-workerd.md`, a draft:
  number it at merge). Releases keep the stock npm `bin/workerd` for
  everything and add `bin/workerd-cluster`, used only for cluster-mode
  workloads. Why not one binary for everything: the microVM guest must
  match the host's workerd, Pyodide snapshots are keyed to the binary,
  `tw dev` would drift, and a target without a build couldn't release.
- **Patches rebased to the current pin, v1.20261217.1** (they were against
  v1.20261208.1). Conflicts came from workerd's new `--multithreaded`
  mode (`SharedClusterNode`, per-thread `ClusterNode::for_worker`): only
  the coordinator's loop answers the degrade request and it stops only its
  own objects, so with worker threads the fence exits as before
  (`SharedClusterNode.workers`, documented in `workerd.capnp`). Plus test
  fixes for upstream API changes (alarm names are bytes; a new
  `NodeRecord` literal needs `stable`).
- **`scripts/workerd-patched.sh`**: clone (read-only, `TW_WORKERD_SRC`),
  checkout the pinned tag, `git am` the patches, run workerd's cluster
  tests, build with workerd's own release config for this OS/arch, verify
  (runs, version, both changes, arch), write
  `dist/workerd-cluster/<os>-<arch>/{workerd-cluster,manifest.json}`.
  Cached on version + patch hashes; `--print-path`.
- **Release**: `scripts/release.sh` includes the build per target when
  present (manifest checked against the pin and the patches), with the
  patches and manifest in `share/tailworks/workerd-cluster/`;
  `release.json` `workerd_cluster`. Notices: `THIRD_PARTY_NOTICES`
  describes the modified workerd; `check-release-notices.sh` enforces it.
  install.sh/get.sh/npm CLI packages carry `bin/` whole: no change.
- **hostd** (`hostd/workerdcluster.go`, `internal/workerdcaps`):
  - capability probe of the binary (schema field / env var names), cached;
  - binary choice: `-workerd` itself if patched, else `workerd-cluster`
    next to it with the same `--version`, else stock with no options;
    Python Workers keep the stock binary (Pyodide snapshots);
  - `degradeOnLeaseLoss = true` (`hostd/gen/cluster.go`) and a watcher:
    cluster port `/ready` not 200 + the degrade line in `workerd.log` →
    `bucket_unreachable`, wait for the bucket, SIGTERM; that restart is
    not counted as a crash (`hostd/restart.go`);
  - `WORKERD_CLUSTER_NODE_ID` per instance, persisted in
    `<workload>/cluster-node-id`; a blue/green instance gets a new one.
- **e2e**: the `TestUpstream*` guards now probe the binary (no env var);
  `TestBucketOutage/hostd_and_tw_status` asserts the stateless route
  answers through the outage, and `TestHostdRedeployAndCrash` bounds the
  crash wait, when hostd's workerd has the changes;
  `TestAutoFailover/kill-hostd` accepts that an orphaned patched workerd
  stays up without its objects.
- Docs: `docs/do-replication.md` ("Bucket outages and crashes"; the two
  known limits are gone), `docs/design/upstream/*`, ADR-056 amendment,
  `docs/RELEASING.md` (rebase on a pin bump).

## Tests

workerd (bazelisk, this Mac):

- `bazelisk test //src/workerd/server/cluster:cluster_test
  //src/workerd/server/cluster/logic:cluster-logic_test
  //src/workerd/server:workerd-cli_test
  //src/workerd/server/server:workerd-server_test` on v1.20261217.1 + the
  rebased patches: all pass (cluster 298, server 399, CLI 229 in 4
  shards), including the six new tests.
- `sh scripts/workerd-patched.sh` (TW_WORKERD_SRC=~/dev/workerd): applied
  both patches, tests passed (cached), built `release_macos_arm64` in
  16 min, verified. 150 MB (the npm one: 149 MB).

tailworks:

- `TW_WORKERD=<patched> go test -tags e2edocluster -run TestUpstream
  ./e2e/docluster/`: both pass. Degrade: left the cluster 11.7 s into
  the stall, 0 of 360 stateless probes failed, DO request failed in 4 ms;
  restart on the same disk served 10/10. Node id: object answered 34 ms
  after restart, alarm ran on the new process.
- `TW_WORKERD=<patched> make e2e-do-cluster`: all pass except
  `TestAutoFailover/kill-hostd`, which asserted that the orphan exits;
  fixed (above) and rerun: `TestAutoFailover` passes (orphan held no
  object: h2 answered 0.10 s after active, 10/10). Under hostd with the
  patched workerd: bucket_unreachable 11.8 s into the outage, 0 of 212
  stateless probes failed, replicated again 2.7 s after the bucket came
  back; crash restart: object answered 364 ms after kill -9 (17.7 s
  stock).
- `make e2e-do-cluster` (stock npm workerd): pass; the two `TestUpstream*`
  skip (the probe finds neither change). Stock behaviour unchanged: the
  crash restart's object answered at 18.2 s, 100 of 203 stateless probes
  failed in the outage (not asserted without the change).
- Release layout (stock `workerd` + `workerd-cluster` side by side as
  `TW_WORKERD`'s dir): `TestBucketOutage/hostd_and_tw_status` and
  `TestHostdRedeployAndCrash` pass with hostd picking the sibling: 0 of
  212 stateless probes failed, object 375 ms after kill -9.
- `sh scripts/release.sh 0.0.0-pw.1 darwin-arm64` with the build in
  `dist/workerd-cluster/`: tarball with `bin/workerd-cluster` and its
  patches, both workerds run, `check-release-notices` ok.
- `make lint`: pass. `make test`: pass except `TestPanicGuardRoster`
  (roster updated for the new watcher, then pass) and `TestPublicIngress`
  ("expose off cut the in-flight stream after 1.18 s, want < 1 s", while a
  bazel build loaded the machine; passes on rerun).
- After merging origin/master (2026-12-20, CODE_OF_CONDUCT): `make lint`
  and `make test` pass.
- `make changes-check`: no upgrade-relevant paths, so no `e2e-upgrade`.
  The runtime wrapper (`hostd/gen`) changed only in the cluster section,
  which `e2e-compat` doesn't set: not run.

## Follow-up (not in this branch)

`release.yml` doesn't build `bin/workerd-cluster` yet: see the PR's
follow-up issue text. Until then a maintainer runs
`scripts/workerd-patched.sh` per target and `make release` with the
builds in `dist/workerd-cluster/`.
