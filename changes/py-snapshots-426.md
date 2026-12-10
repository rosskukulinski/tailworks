---
kind: feature
upgrade: [compat-date]
---
Python Workers start about 0.6 s faster on the process tier, including
`tw dev`. hostd restores Pyodide from a baseline memory snapshot instead of
starting it from scratch (FastAPI example: first response after about
0.9 s instead of 1.5 s).

- **What it holds:** Pyodide's memory right after start-up, with none of
  the app's code or data.
- **How it's made:** hostd produces it once per workerd version and
  compatibility date/flags, under the host's sandbox, and checks its
  SHA-256 before every start.
- **Where it lives:** in `<pyodide dir>/snapshots/`, which workerd can read
  but not write.

The Python worker now always runs with `disable_python_dedicated_snapshot`,
so it accepts a baseline snapshot. The flag only selects the snapshot
type.

The microVM tier is unchanged. Dedicated (per-app) snapshots are not made
(#426).
