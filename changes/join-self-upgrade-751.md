---
kind: feature
upgrade: [cli-json]
---
A host joined with `tw up --join` takes fleet upgrade runs again, as a
hand-run `tw-hostd -self-upgrade` did before `tw up --join` existed. When
tw runs from a release tarball (install.sh prefix), the supervisor starts
the host agent with `-self-upgrade`; once an upgrade run has installed the
new release there (exit status 75), the supervisor restarts itself in
place from the new `tw`, which starts the new host agent. An npm install
doesn't upgrade itself, because npm owns its binaries: the run shows that
host as an operator step and waits until it is upgraded there with npm and
`tw up`. On the joined host, `tw status` (an `upgrades` line, and
`selfUpgrade` in `--json`) and `tw doctor`'s transport row say which
applies.

Fixed: a fleet upgrade run never got past the push to a host that upgrades
itself. mgmt read the host's answer into nothing, counted that as a failed
push, pushed the release again every few seconds while the host kept
installing it, and paused the run after `--settle`.
