Last update: 2026-12-12 10:00 PT. `tw up` after `tw down` on macOS works again.

## Fix

`tw down` stops the launchd agent with `launchctl kill SIGTERM`, which
leaves it loaded. `tw up` then ran `launchctl bootstrap` on the loaded agent,
which fails on recent macOS with only `Bootstrap failed: 5: Input/output
error` (no "already" in the output), so `tw up` returned `service_failed`.
`launchdInstall` now skips the bootstrap when `launchctl print` shows the
agent is loaded and goes straight to `kickstart`.

## Tests

- Reproduced: `launchctl bootstrap gui/501 <plist>` on a loaded, stopped
  agent exits 5 with that message.
- `gofmt -l cmd/tw`, `go vet ./cmd/tw`, `go build ./cmd/tw`: clean.
- `make changes-check`: ok.
- Not run: full `make lint test` (left to CI). Not verified end to end
  against a live launchd agent.
