---
kind: security
upgrade: []
---
Internet egress (Workers' `fetch()` and containers' `enableInternet`) now
refuses Azure's wire server `168.63.129.16`, a cloud metadata endpoint on a
public address that the range-based SSRF guard let through (issue #921).

A `tailnet.egress.internet` entry that is an IPv6 address with a zone
(`fe80::1%eth0`) now fails the deploy, and a list deployed before this
skips such an entry instead of allowing the address without its zone
(issue #930).
