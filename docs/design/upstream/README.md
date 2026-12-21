# Upstream changes: the patched workerd

Changes to another project that close a gap better than a workaround here.
Each change has a markdown file that explains the gap, the change and its
tests, written up as issue and pull request text, and a `.patch` against
the tag tailworks pins (`git format-patch` output, so `git am` applies it).
Nothing in this directory has been posted to the other project.

The two workerd patches are what releases build `bin/workerd-cluster`
from, the workerd that replicated workloads run
([ADR-patched-workerd](../adr/patched-workerd.md)). They apply in the
order below.

| Change | For | Patch against |
| --- | --- | --- |
| [workerd: degrade instead of exit on lease loss](workerd-degrade-on-lease-loss.md) | [#696](https://github.com/rosskukulinski/tailworks/issues/696) | workerd v1.20261217.1 |
| [workerd: a stable cluster node id](workerd-stable-node-id.md) | [#697](https://github.com/rosskukulinski/tailworks/issues/697) | workerd v1.20261217.1, after the degrade patch |

## Building the patched workerd

```sh
sh scripts/workerd-patched.sh
```

It applies the patches to the pinned tag in a clone of workerd, runs
workerd's cluster tests, builds the release binary for this machine into
`dist/workerd-cluster/<os>-<arch>/`, and checks it. Then run the e2e
tests against it. They run whenever the workerd under test has the
changes (`internal/workerdcaps`), and skip against the stock one:

```sh
TW_WORKERD=$(sh scripts/workerd-patched.sh --print-path) make e2e-do-cluster
```

## On a workerd pin bump

The patches must apply to the new tag and pass: run the script; if a patch
doesn't apply, rebase it in the script's workerd checkout
(`~/.cache/tailworks/workerd-src`), regenerate it with `git format-patch`,
and update the table above. The stable node id patch sits on top of the
degrade patch only because both add a `ClusterConfig` field (`@8`, `@9`);
on its own it would take `@8`. If a workerd release gains an equivalent
change, drop that patch and its tailworks options follow the binary.
