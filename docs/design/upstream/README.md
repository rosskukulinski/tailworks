# Upstream changes tailworks needs

Drafts of changes to other projects that tailworks needs, and that are
better made there than worked around here. Nothing in this directory has
been posted upstream: the maintainer decides whether, when and how to
submit each one.

Each change has a markdown file with the text of the upstream issue and
pull request, and a `.patch` against the tag tailworks pins
(`git format-patch` output, so `git am` applies it).

| Change | For | Patch against | Status |
| --- | --- | --- | --- |
| [workerd: degrade instead of exit on lease loss](workerd-degrade-on-lease-loss.md) | [#696](https://github.com/rosskukulinski/tailworks/issues/696) | workerd v1.20261208.1 | Draft, not submitted |
| [workerd: a stable cluster node id](workerd-stable-node-id.md) | [#697](https://github.com/rosskukulinski/tailworks/issues/697) | workerd v1.20261208.1, after the degrade patch | Draft, not submitted |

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

## Submitting

workerd takes pull requests from forks of `cloudflare/workerd`. For each
change:

1. Rebase the patch onto workerd's `main`. `ClusterConfig` gains fields
   there between releases, so give the new field the next free ordinal
   (`@N`) at that point. The stable node id patch is written on top of the
   degrade patch only for that ordinal: submitted alone, its field takes
   the degrade field's number.
2. Open the issue first with the issue text, then the pull request with the
   pull request text, linking the issue.
3. Once a workerd release carries it, bump the pin (an upgrade-relevant
   change: `make e2e-do-cluster`), and do the tailworks side that each
   draft lists.
