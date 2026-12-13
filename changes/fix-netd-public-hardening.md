---
kind: security
upgrade: []
---
Two hardenings of netd from the December 2026 security audit (#883, #884).

- **Public error bodies name nothing on the host.** A Funnel client whose
  request hit a platform error (the workload down, its host fenced, the
  ingress socket missing) used to get the error's full detail: the ingress
  socket path under the state directory (on macOS, the operator's login),
  the workload name, the stall reason. It now gets a fixed
  `upstream_unavailable` body; the detail goes to the host's log (one line
  per 10 s per public node for the same error). Tailnet callers still get
  the full detail. A Worker's own 5xx responses pass through unchanged.
- **The SSRF guard follows the host's addresses.** The "address of this
  host" check of both internet egress paths (Workers' `fetch()`, containers'
  `enableInternet`) read the host's interface addresses once at start. An
  address acquired later (an IPv6 temporary address, a DHCP renewal, a VPN
  coming up) was dialable until restart. netd now re-reads them every 30 s
  and on every link change; the container egress proxy asks on each check.

Operator action: none.
