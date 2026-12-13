---
kind: security
upgrade: []
---
The microVM tier's root helper (`tw-vmhelper`) now bounds what a
connection can cost it. Its socket is open to every local user (the peer
uid is what authorizes), and before this a connection that sent nothing
held a goroutine and a 1 MiB buffer for as long as it liked, with no cap on
how many; the helper reads a request into a 64 KiB buffer only once a
packet has arrived, drops an authorized connection that sends nothing for
ten seconds, serves at most `maxConns` connections at once (default
`maxVMs` + 64, in `/etc/tailworks/vmhelper.json`; the next gets a
`capacity` refusal) and answers a refused uid at most eight at a time. Two
hardening fixes ride along: a volume whose VM exits while it is being
attached is released instead of staying busy until the helper restarts,
and every file the helper opens as root under a VM's chroot (which the
jailed VMM owns) is opened without following symlinks and checked to be
the VMM's own regular file, socket or the helper's device node first.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.
