---
kind: security
upgrade: []
---
The clients that read answers from servers a tenant chooses now cap the
answer's headers instead of accepting net/http's default of 10 MiB (#1122,
the same class as #1115). A Worker's `fetch()` (to tailnet peers and the
internet) reads at most 1 MiB, the same cap as the ingress proxies. Over
it, the fetch gets `502 dial_failed` and the detail names the cap. Before,
a server the tenant runs could make every fetch in flight hold about
10 MiB in the hostd that every tenant on the host shares. Webhook
delivery, the exit node's DNS-over-HTTPS client and mgmt's calls to hosts
read at most 64 KiB; over it, the delivery or call fails. workerd's own
`fetch()` already refuses answer heads of a few hundred KiB, so Workers
see no change below that. `docs/limits.md` "Requests" and
`security/LEDGER.md` (`H-egress-answer-header-cap`) have the details.

Operator action: none.
