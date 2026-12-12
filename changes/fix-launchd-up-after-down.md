---
kind: fix
upgrade: []
---
On macOS, `tw up` after `tw down` failed with `service_failed`
(`launchctl bootstrap … failed: Bootstrap failed: 5: Input/output error`).
`tw down` stops the login service but leaves it loaded, and `tw up` tried
to load it again. `tw up` now starts the loaded service instead.
