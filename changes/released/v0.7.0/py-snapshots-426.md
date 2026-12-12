---
kind: feature
upgrade: [compat-date, protocol]
---
Python Workers start about 0.6 s faster. hostd restores Pyodide from a
baseline memory snapshot instead of starting it from scratch, on the
process tier (including `tw dev`) and in a microVM (FastAPI example on the
process tier: first response after about 0.9 s instead of 1.5 s).

- **What it holds:** Pyodide's memory right after start-up, with none of
  the app's code or data.
- **How it's made:** hostd produces it once per workerd version and
  compatibility date/flags, under the host's sandbox, and checks its
  SHA-256 before every start.
- **Where it lives:** in `<pyodide dir>/snapshots/`, which workerd can read
  but not write.
- **In a microVM:** hostd sends the snapshot in the VM's bundle with its
  SHA-256, and guestd checks it before the guest's workerd loads it. hostd
  sends it only when the guest image's workerd is the host's build;
  otherwise the VM starts without one. A microVM host now fetches the
  pinned Pyodide bundles once (about 53 MB) to make the snapshot.

The Python worker now always runs with `disable_python_dedicated_snapshot`,
so it accepts the baseline. Apps whose compatibility date (2025-10-16 or
later) or flags select dedicated snapshots therefore run their top-level
code at every cold start, not once at deploy as on Cloudflare. Dedicated
snapshots are #768.

Operator action: install the guest image from this release; an older guest
ignores the snapshot.
