# ADR-065: Locks and leader election are a Durable Object pattern with fencing tokens from lease epochs, shipped as the `lock` template, not a platform service

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what was built and shipped in
tailworks 0.2.0 (issue #26): the `lock` template (`js/packages/create-tailworks/templates/lock`),
the lease epoch in `ctx.tailnet.self().epoch` (`hostd/http.go`), the restore
fence (`tw-mgmt restore-fence`, ADR-041 §8). Results:
[locks.md](../../locks.md) (measured), `hostd:TestLockTemplate`,
`hostd:TestStallFence`, `make e2e-locks` (`e2e/locks:TestLocksFailover`),
the dataplane chaos loop (`e2e/dataplane:TestDataplane`, D1 and D2).
Backfilled from the 2026-12 ADR review (issue #918).

## Context

- Hosted platforms sell "only one worker handles this task at a time, with
  a lease that renews while the work runs" as a product. On tailworks the
  Durable Object model gives it: a named object runs single-threaded in
  one place, and the host's lease on the workload (ADR-011, ADR-028) keeps
  it in one place.
- What a lock needs beyond that: a holder identity that cannot be forged,
  a token the systems being written to can use to refuse a stale holder, a
  way to release a stuck holder, and a stated behaviour when the lock's
  host dies or loses its lease.
- The platform already had each as a primitive: WhoIs identity per caller
  (ADR-026), a lease epoch raised on every deploy and move (ADR-028),
  `tw kill` as a network cut (ADR-006), and the host's self-fence (30 s)
  under the lease (45 s).

## Decision

1. **Locks are tenant code.** A named Durable Object as a mutex, leases
   with renewal, and leader election ship as the `lock` template
   (`tw init my-locks --template lock`), a small service and client. There
   is no lock API in mgmt or hostd.
2. **Fencing tokens come from the lease epoch.** Every acquire returns
   `token = max(lastToken + 1, epoch × 10⁹ + 1)`, where `epoch` is the
   workload's lease epoch on the lock's host (`ctx.tailnet.self().epoch`).
   mgmt raises the epoch on every deploy and every move and never reuses
   one; a restore of mgmt's store raises every epoch by 2²⁰
   (`tw-mgmt restore-fence`, run by `tw restore` and `tw upgrade`'s
   rollback). So a lock that starts empty on a new host still issues tokens
   above every old one.
3. **The holder is a tailnet identity**: the caller's verified node, not a
   string the client sends. Renew and release by another node are refused
   (`403 not_holder`); acquire, release and expiry are audit notes
   (`tw audit`).
4. **Safety across a takeover is the platform's fence, not the lock's.**
   The old host stops serving its stateful workloads 30 s after its last
   good heartbeat; a new host cannot take the workload before the 45 s
   lease runs out; so the template's lease TTL must fit the gap
   (`ttl ≤ 45 − 30 − heartbeat − margin ≈ 10 s`), which the docs state and
   the platform does not enforce.
5. **Emergency release is `tw kill` on the holder** (its node is cut off,
   so it cannot renew). **The kill switch is `tw kill` on the lock object**:
   that name answers `410 killed` from then on; it is not a release.

## Alternatives considered

- **A platform lock service in mgmt** (a lock table with conditional
  writes, like the leases). Puts the control plane on a tenant hot path, a
  lock request per job per second across tenants, which the maintainer
  rejected for stores (#38, ADR-060) and which ADR-011's fail-static rule
  would turn into "no locks while mgmt is unreachable".
- **A lock primitive in the runtime** (`ctx.tailnet.lock()`). Would hide
  the fence semantics a tenant has to understand anyway: a holder that
  believes it still holds the lock after the fence. The template makes the
  token explicit and the client code readable.
- **Tokens from a counter alone.** Not monotonic across a takeover that
  starts the object empty; the epoch term makes them monotonic without a
  shared counter.
- **Doing nothing (document the DO pattern, ship no template).** The
  fencing and TTL arithmetic is easy to get wrong; the template is where
  it is measured.

## Consequences and residual risks

- Mutual exclusion is as good as the fence: in 75 chaos takeovers on macOS
  and Linux, some with the host's clock stepped minutes forward or back, no
  stale copy answered after the new one ([locks.md](../../locks.md)). The
  takeover gap is about 45 s; without a DO bucket there is no automatic
  failover, so the lock fails closed until `tw deploy --force-takeover`
  (or `tw host rm`); with one, mgmt moves the workload and the lock's state
  comes back from the bucket (ADR-056).
- A move without a bucket forgets every holder (storage does not move), so
  a holder's lease must run out before a takeover can happen: the TTL bound
  in decision 4 is a correctness condition on tenant code, documented and
  not enforced.
- The fence cannot recall a request already in flight; the fencing token
  is the tenant's protection on the write side, and it only works where the
  written-to system checks it.
- Residual: the template's own lease runs on the object's clock; a clock
  step on the host within the lease window is covered by the platform's
  monotonic fence, not by the template ([locks.md](../../locks.md),
  "Clocks"). Overlaps of the #566 kind affect stateless workloads only; a
  lock is stateful and fenced.
