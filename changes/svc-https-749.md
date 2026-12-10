---
kind: feature
upgrade: [feature-string]
---
A workload with both `tailnet.service` and `tailnet.https` is now served on
`https://<service>.<tailnet>.ts.net/` too, with a certificate for the
Service's own name. tailworks terminates the TLS itself (not Tailscale's
serve), so the Worker still sees the real caller, and an `https://`
`request.url`. The Service definition lists `tcp:443` next to `tcp:80`
while `https` is on; `tw deploy` prints the `https://` Service URL, the
caller grant it and `tw policy` print for the `svc:` name covers both
ports, and the preflight warns about a caller whose grant to the Service
covers `tcp:80` but not `tcp:443`.

Such a workload is placed only on hosts that offer the new
`service-https` feature.

Operator action: upgrade the hosts before deploying a workload with both
settings, and add `"tcp:443"` to the `ip` of your callers' grants to the
`svc:` name.
