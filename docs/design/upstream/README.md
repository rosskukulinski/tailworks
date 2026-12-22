# Upstream changes: the patched workerd

Changes to another project that close a gap better than a workaround here.
Each change has a markdown file that explains the gap, the change and its
tests, written up as issue and pull request text. Nothing in this directory
has been posted to the other project.

The two workerd changes live as commits in the fork
[rosskukulinski/tailworks-workerd](https://github.com/rosskukulinski/tailworks-workerd), one branch per workerd
version (`patched/v<version>`: workerd's tag plus the changes). The fork's
CI builds them for each release target and publishes a release
(`v<version>-tw.<n>`), which tailworks pins in
`scripts/workerd-cluster.json` and ships as `bin/workerd-cluster`, the
workerd that replicated workloads run
([ADR-patched-workerd](../adr/patched-workerd.md)).

| Change | For | Commit on `patched/v1.20261217.1` |
| --- | --- | --- |
| [workerd: degrade instead of exit on lease loss](workerd-degrade-on-lease-loss.md) | [#696](https://github.com/rosskukulinski/tailworks/issues/696) | [f342408](https://github.com/rosskukulinski/tailworks-workerd/commit/f34240802a63be32e8a6aeff60191846d2430fb4) |
| [workerd: a stable cluster node id](workerd-stable-node-id.md) | [#697](https://github.com/rosskukulinski/tailworks/issues/697) | [fc4e0ba](https://github.com/rosskukulinski/tailworks-workerd/commit/fc4e0bafdf3594d15907e8a8d62cae87032bbdcc) |

## Getting the patched workerd

```sh
sh scripts/workerd-patched.sh
```

It downloads the pinned release's build for this machine into
`dist/workerd-cluster/<os>-<arch>/` and checks it against the pin. Then
run the e2e tests against it. They run whenever the workerd under test has
the changes (`internal/workerdcaps`), and skip against the stock one:

```sh
TW_WORKERD=$(sh scripts/workerd-patched.sh --print-path) make e2e-do-cluster
```

To try a change to the patches before the fork has a release, build it in
a clone of the fork (`bazel build //src/workerd/server:workerd`) and set
`TW_WORKERD` to `bazel-bin/src/workerd/server/workerd`.

## On a workerd pin bump

`scripts/workerd-patched.sh` (and so `make release`) refuses a pin whose
workerd version isn't the one in `package-lock.json`. Rebase the changes
onto the new tag in the fork (its README: `rebase.sh`, the cluster tests,
then the **Build patched workerd** workflow), pin the new release with
`sh scripts/workerd-patched.sh --pin v<version>-tw.1`, and run `make
e2e-do-cluster` with `TW_WORKERD` set to it. The stable node id change sits
on top of the degrade change only because both add a `ClusterConfig` field
(`@8`, `@9`); on its own it would take `@8`. If a workerd release gains an
equivalent change, drop that commit and its tailworks options follow the
binary.
