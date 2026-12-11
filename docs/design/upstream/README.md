# Upstream changes: reference material

Reference material for gaps that a change in another project would close
better than a workaround here. Each change has a markdown file that
explains the gap, the change and its tests, written up as issue and pull
request text, and a `.patch` against the tag tailworks pins
(`git format-patch` output, so `git am` applies it). Nothing in this
directory has been posted to the other project.

| Change | For | Patch against |
| --- | --- | --- |
| [workerd: degrade instead of exit on lease loss](workerd-degrade-on-lease-loss.md) | [#696](https://github.com/rosskukulinski/tailworks/issues/696) | workerd v1.20261208.1 |
| [workerd: a stable cluster node id](workerd-stable-node-id.md) | [#697](https://github.com/rosskukulinski/tailworks/issues/697) | workerd v1.20261208.1, after the degrade patch |

## Trying a patch locally

```sh
git clone https://github.com/cloudflare/workerd && cd workerd
git checkout -b tw-upstream v1.20261208.1
git am /path/to/tailworks/docs/design/upstream/workerd-degrade-on-lease-loss.patch
git am /path/to/tailworks/docs/design/upstream/workerd-stable-node-id.patch
bazelisk test //src/workerd/server/cluster:cluster_test //src/workerd/server:workerd-cli_test
bazelisk build //src/workerd/server:workerd
```

Then run the tailworks e2e tests that need the changes against that
binary (they skip against the pinned workerd):

```sh
TW_WORKERD=$PWD/bazel-bin/src/workerd/server/workerd \
TW_DOC_UPSTREAM=degrade,node-id \
  go test -tags e2edocluster -count=1 -v -run TestUpstream ./e2e/docluster/
```

## If a workerd release gains an equivalent change

Bump the pin (an upgrade-relevant change: `make e2e-do-cluster`), and do
the tailworks side that each file lists. The stable node id patch sits on
top of the degrade patch only because both add a `ClusterConfig` field
(`@8`, `@9`); on its own it would take `@8`.
