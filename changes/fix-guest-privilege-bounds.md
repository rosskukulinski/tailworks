---
kind: security
upgrade: []
---
In a microVM guest, workerd now runs as an unprivileged user (`workerd`,
uid 1000) instead of as root. tw-guestd, the guest's PID 1, stays root: it
alone reads the config drive (root-only once read), holds the
control-channel token and mounts the Durable Object volume, which it hands
to that user. Before, code that escaped V8 inside a guest was root in that
guest: it could read its own VM's control token, trace tw-guestd and forge
its VM's reports to the host. The VM boundary already kept it from the host
and from other tenants; this closes the in-guest step (issue #893). The
first start of a workload after the upgrade hands the files on its volume to
the new user, once.

tw-hostd also bounds what a guest can make it keep: at most 64 guest stage
timings of at most 64 bytes a name, and at most 64 guest connections waiting
for their first line at once (issue #894).
