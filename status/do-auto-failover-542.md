Last update: 2026-12-10 14:30 PT. Phase 3 of #542: replicated workloads move with their objects and fail over automatically.

# Automatic failover of replicated DO workloads (#542 phase 3)

Follows `status/do-cluster-hostd.md` (#698) and `status/do-bucket-probe.md`
(#718). Design: ADR-056; operator doc: `docs/do-replication.md`,
"Moves and automatic failover".

## What's built

- **Bucket identity.** `hostd/dobucket/fingerprint.go`: a 16-hex fingerprint
  of scheme, endpoint, bucket and prefix. hostd advertises it as the host
  feature `do-bucket:<fp>` (`internal/features/dobucket.go`,
  `hostd/versions.go`). No API field was added.
- **mgmt (`mgmt/dofailover.go`).** A workload is "replicated" when its current
  deployment last reported `replicated` or `bucket_unreachable` and its host
  advertises a do-bucket feature.
  - Placement requires that feature on the next host (`doBucketNeed`) unless
    the deploy sets `forceTakeover`. `featureGap` explains a missing bucket.
  - `guardTakeover` (silent host) and `move_unconfirmed` (`--replace` off a
    live host) allow the move without `forceTakeover` when the target has the
    same bucket. Audit: `forced:false`, `doReplicated:true`.
  - `tw host drain` moves replicated workloads without
    `--allow-local-state-loss`.
  - Failover pass every 5 s on every replica: silent, registered hosts with a
    bucket; their stateful, replicated, non-replica assignments whose lease
    expired are redeployed (By `tw-failover`). Serialised per workload with
    `LockName` and re-checked under it; a failure waits 1 min.
- Docs: do-replication.md (new section, known limit for #501), hosts.md,
  upgrading.md, locks.md, CLI flag help, spec descriptions; `changes/do-auto-failover-542.md`.

## Tests

- `go test ./mgmt -run TestDO -count=10`: pass (takeover matrix, replace and
  drain, failover pass, things it must leave alone).
- `go test ./hostd -run TestFeaturesDOBucket`, `go test ./hostd/dobucket`: pass.
- `make e2e-do-cluster` `TestAutoFailover` (local RustFS, Seatbelt):
  - partition: moved at t0+46.7 s to h2 (h3 has no bucket), object answered
    0.09 s after activation, 236/236 acked writes; h1 revoked on reconnect.
  - kill -9: moved at t0+46.8 s, answered after 0.07 s, 10/10 acked writes.
  - The first run caught a bug (failover redeployed without the bundle:
    `Assignments` omits it); fixed and covered by the unit test.

- After merging origin/master: `make lint` pass; `make test` pass (a first
  run caught a race: the failover loop read the store clock in every unit
  test's Mgmt; it now runs only when `Config.DOFailoverInterval` is set,
  which internal/mgmtd always does).
- Full `make e2e-do-cluster`: 18 of 19 pass; `TestRouting` (raw workerd, no
  mgmt/hostd) failed once with a bucket lease renewal timeout at load ~13,
  then passed `-count=3` alone.
- Offloaded to mbp: `make e2e-placement`, `make e2e-locks`, `make test-pg`,
  `make e2e-upgrade`: pass.

## Gaps and next steps

- Stateless workloads on a lost host still aren't moved automatically.
- Replica groups are skipped by the failover pass.
- #501: egress from a host resuming from a stall isn't fenced (DO writes are,
  by the bucket).
- Hosts reaching one bucket through different endpoint URLs don't match.
- Removed hosts (`tw host rm`) aren't swept by the failover pass.
