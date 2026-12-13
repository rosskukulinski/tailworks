Last update: 2026-12-12 PT (merged origin/master; make lint ok; netd/publicip, netd, netd/sbxnet, hostd/bundle ok; unrelated mgmt, cmd/tw, hostd packages timed out on a machine at load ~190). Fixes #921 (FZ-01) and #930 (FZ-10) in netd/publicip.

## What changed

- #921: `blockedNets` lists Azure's wire server `168.63.129.16/32` under a
  "cloud metadata on public addresses" comment. `TestBlocked` covers
  `168.63.129.16` and `::ffff:168.63.129.16`. The fuzz harness moves the
  prefix from `knownGaps` to `mustBlock` and drops `knownGaps`.
  docs/security-model.md's SSRF list names it.
- #930: `EntryPortOK` refuses an IPv6 literal with a zone
  (`fe80::1%eth0`, `[fe80::1%eth0]:25`), so the deploy fails; the
  tailworks.jsonc parse (hostd/bundle/internet.go) gives a zone-specific
  message. `ParseAllowlist` skips a zoned entry (it allows nothing) instead
  of storing the unzoned address. `FuzzAllowlistEntry` loses the FZ-10
  gate and the zone-dropping branch; it now checks a zoned entry is refused
  at deploy and allows nothing. `TestInternetEgressZone` covers the deploy.
- Release note: changes/fz-publicip-921-930.md (kind security).

## Commands run

- `TW_FUZZ_STRICT=1 go test ./netd/publicip/`: ok
- `TW_FUZZ_STRICT=1 go test -run '^FuzzAllowlistEntry$' ./netd/publicip/`: ok (saved input `0:100::1%0` passes)
- `go test -run TestInternetEgress ./hostd/bundle/`: ok
- `TW_FUZZ_STRICT=1 go test -fuzz='^FuzzBlocked$' -fuzztime=30s ./netd/publicip/`: ok (3.5M execs)
- `TW_FUZZ_STRICT=1 go test -fuzz='^FuzzAllowlistEntry$' -fuzztime=30s ./netd/publicip/`: ok (617k execs)
- `make changes-check`: ok
- `make lint test` (after merging origin/master): lint ok; netd, netd/publicip,
  netd/sbxnet, hostd/bundle and the rest ok; mgmt, cmd/tw and hostd hit the
  20m test timeout (TestAuthz*, TestR2Streaming, ...) with the machine at
  load average ~190 from other agents. None of them touch this change; CI is
  the check for those.

## Skipped

- `make e2e-public`: needs a real tailnet and Funnel credentials.
