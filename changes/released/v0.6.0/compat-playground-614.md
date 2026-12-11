---
kind: fix
upgrade: []
---
workerd now gets the host's raised open-file limit. Go restores the soft
limit it was started with in every child process, and under launchd (a
`tw up` on macOS) that is 256, so a Worker with many SQLite-backed Durable
Object classes, such as the Agents playground, ran out of file descriptors
and answered with 500s and 503s.
