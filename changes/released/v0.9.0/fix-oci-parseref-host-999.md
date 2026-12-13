---
kind: fix
upgrade: []
---
An image reference whose registry is not a valid host (for example
`ghcr.io#evil/x`, `a b.c/x`, `.com/x` or `a_b-c.d/x`) is now refused with
`image reference "...": bad registry host "..."` instead of being parsed
and dialled. Registry hosts follow Docker's reference grammar: a DNS name,
an IPv4 address or a bracketed IPv6 literal, with an optional port.
