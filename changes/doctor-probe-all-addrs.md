---
kind: fix
upgrade: []
---
`tw doctor`'s `public_probe` tries every address public DNS returns for a
Funnel name, not only the first. On a machine without IPv6, the probe used
to fail with "network is unreachable" on the name's IPv6 address even
though the IPv4 one answered.
