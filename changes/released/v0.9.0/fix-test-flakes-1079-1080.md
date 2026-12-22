---
kind: fix
upgrade: []
---
`tw dev --inspector-port 0` now serves the debugger on a free loopback
port, as `--port 0` and `--console-port 0` already do, and prints the port
it picked (with `--json`, the `inspector` event's `addr` has it). Before,
0 turned the inspector off, the same as leaving the flag out. Without the
flag there is still no inspector.
