Last update: 2026-12-10 16:40 PT. #695 attributed: the ~5 ms per commit is macOS F_FULLFSYNC inside workerd.

# Cluster-mode commit latency (#695)

## Finding

The ~5 ms that a gated DO write spends outside its log PUT and its
`leader.json` GET is all before the PUT reaches the bucket proxy. On macOS
it is one `fcntl(F_FULLFSYNC)` on the object's `.sqlite-wal`, 6.1 ms p50
(fs_usage, 418 writes), on workerd's event-loop thread. A replicated
object's SQLite runs on workerd's KJ VFS (the WAL-capturing directory has
no fd), whose `xSync` is `kj::File::datasync()`, which is `F_FULLFSYNC` on
Apple. Local-disk mode uses SQLite's native VFS: plain `fsync()`, 0.03 ms.
Linux (Lima arm64, ext4) pays ~1.2 ms total outside PUT + GET; both modes
`fsync()` there at ~0.5 ms.

Counterfactual (interposer turning F_FULLFSYNC into fsync, experiment
only, not shipped): `TestCommitLatency` macOS cluster p50 14.7 → 6.1 ms,
p99 126 → 11.6 ms, outside PUT+GET 6.2 → 0.95 ms, 16 writers 138 → 1323
writes/s.

Not in tailworks: hostd's bucket proxy isn't in this path (the test
harness's own proxy sees the PUT arrive after the sync), connections are
reused (400/400), TCP_NODELAY is set by both sides. No workerd flag turns
the sync off (`serve` hardcodes `syncStorage`). Upstream fix options are
in ADR-056 §Measured. Nothing was filed upstream.

## Changes

- `e2e/docluster/latency_phases_test.go`: `TestCommitPhases`, per-phase
  breakdown of each sequential write; the bucket proxy now records the
  connection, body end and upstream head of each request.
- `TestCommitLatency`: matches `leader.json` (workerd renamed `own.json`,
  so the GET had been counted as unexplained), and uses the bucket name
  `rf.bucket` returns (a `TW_DOC_S3_ENDPOINT` run creates a suffixed one).
- ADR-056 §Measured and docs/do-replication.md: the attribution.

## Tests

- `make e2e-do-cluster` (macOS, Docker RustFS): PASS, all 18 tests (434 s).
- `TestCommitPhases` + `TestCommitLatency` on Linux (Lima twd-dev) against
  the nas-1 RustFS bucket: PASS.
- `make lint`: ok. `make changes-check`: ok (nothing upgrade-relevant).
- `make test` (on mbp via mbp-test.sh): all pass except
  `cmd/tw TestUpgradePlanGolden`, which depends on the mbp's home dir;
  it passes locally (`go test ./cmd/tw -run TestUpgradePlanGolden`). The
  branch doesn't touch `cmd/tw`.
