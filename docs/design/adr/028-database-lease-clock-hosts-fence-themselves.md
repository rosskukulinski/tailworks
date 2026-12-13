# ADR-028: The database is the lease clock, and hosts fence themselves for stateful namespaces

**Date:** 2026-11-11
**Status:** Amended (2026-12-12, by [ADR-068](068-mgmt-replicas.md); see the amendment under the decision). Accepted and implemented: §1–2 (tailworks mm-loop F1/F2); **§3 re-decided by Ross (2026-11-11, second interview)** after a correction: hostd already self-fenced every workload after 9 s. Guarded moves (tailworks F4) are implemented.
**Updated 2026-12-09 (issue #489):** the host heartbeat default is now 1 s
(`hostd.DefaultHeartbeat`, the value `tw up` already used) for every host,
not only `tw up`'s. The fence and the lease are unchanged, so the margin in
§3–4 only grows.

**Context.** The multi-replica mgmt test loop (tailworks `e2e/multimgmt`, H10)
showed that lease expiry and host liveness use each mgmt replica's own wall
clock.
- With ≥ 10 s of skew, redeploys of a healthy workload are refused.
- With ≥ 12–15 s, a healthy, heartbeating lease holder is displaced.

Separately, hostd stops serving a namespace only on an explicit `revoke`
in a heartbeat response. A host cut off from mgmt keeps serving forever,
even after its lease has expired and been reassigned. ADR-011's
fail-static covers mgmt when the *store* is unreachable. It says nothing
about the host side.

**Decision.**
1. **One clock.** Every time-based ownership decision is made with the
   store's clock, inside the same SQL statement that reads or writes it:
   lease acquire, renew and expiry; host `last_seen` and liveness; key
   release windows; revocation windows; TTL reaping. Replica wall clocks
   are used only for informational timestamps.
2. **Skew guard.** Each mgmt replica measures its offset from the store's
   clock and reports it in `GET /v1/status` (`clock`). `ok=false` above
   2 s, or when the last sample is over 30 s old, and a warning is logged.
   It warns rather than refusing traffic: after (1), wall-clock skew no
   longer affects ownership decisions. What remains on the local clock is
   WIF token `iat`/`exp`, throttles and the policy cache.
3. **Hosts self-fence stateful workloads only; moves are guarded.**
   - **Stateful workloads** (any Durable Object class not marked
     `"fence": "never"`, as computed by mgmt from the bundle and sent in
     each assignment) are fenced by hostd. It undeploys them when no
     heartbeat has succeeded for `FenceAfter`, measured on the monotonic
     clock, and redeploys them on reconnect.
   - **Stateless Workers and `fence: never` classes keep serving** through
     mgmt and store outages. Their platform stores (KV, D1, R2) answer
     reads from the host's copy and refuse writes meanwhile (ADR-044 §8).
   - **Timings:** `FenceAfter` = 30 s, `NamespaceLeaseTTL` = 45 s,
     heartbeat every 1 s (3 s until #489). The fence must stay below the
     lease minus a margin, so a host has stopped serving before its lease
     can be taken over. The goal is to ride out typical database failovers and mgmt
     restarts. Before this decision it was 9 s for every workload.
   - **Guarded moves:** mgmt refuses to move a stateful workload off a
     registered, unreachable host unless the host was removed or the
     deploy sets `--force-takeover` (audited). Once the old host's lease
     has expired, it has already fenced, so a confirmed takeover is safe.
4. **Margins.** The margin covers heartbeat RTT plus clock *rate* drift.
   The lease TTL on the store stays strictly longer than the host's fence
   deadline. mgmt never hands a lease to another holder before
   `expires_at` by the store clock.

**Amendment (2026-12-12, [ADR-068](068-mgmt-replicas.md), issue #897):** As built, §1's
"inside the same SQL statement" is not literal. Each replica samples the
database clock (`clock_timestamp()`) every 5 s and extrapolates between
samples on its own monotonic clock (`mgmt/storeclock.go`, `dbClock`); that
time is passed into the one conditional write that acquires, renews or
expires. A decision's error is the sampling round trip plus the local
oscillator's rate drift since the last sample, the drift §4's margin is
for, and never wall-clock skew. On SQLite (one replica) the store clock is
the machine's clock. §2's list of what stays on the local clock no longer
includes the registration throttle: its state is a store row timed by the
store clock (mm F7). §2's "not-ready" was built as a warning (F2), as §2
already says. The Consequences' "about 12 s" for a partitioned host
predates §3's 30 s fence. The rest of the replica design is
ADR-068. The text above stands.

**Consequences.**
- Correctness of DO state no longer depends on NTP.
- A partitioned host stops serving its stateful objects after about 12 s,
  rather than serving them while another host starts them with empty
  state. That costs availability during mgmt outages; Workers are
  unaffected.
- Self-fencing is required before an automatic failover loop is built.
- Tests: `TestMM_H10_LeaseClockSkew` must pass at 0–20 s of skew, and
  scenarios S3/S4/S8 (stall, partition, skew) must pass.

**Timing relations (added 2026-12-12, issue #900).** The constants below
live next to the code that uses them; several are right only relative to
another one. This table is the one list of those pairs, and
`mgmt:TestTimingRelations` (`mgmt/timing_test.go`) asserts every row, so a
constant changed alone fails CI with the name of its partner. Values are
as of this date; a PR that moves one updates its row.

| Constant (file) | Value | Must satisfy | Why |
|---|---|---|---|
| `hostd.DefaultFenceAfter`, `hostd.MaxFenceAfter` (`hostd/host.go`) | 30 s, 40 s | `DefaultFenceAfter ≤ MaxFenceAfter`; `MaxFenceAfter + mgmt.FenceMargin ≤ mgmt.NamespaceLeaseTTL` | §3–4: a host has stopped serving its stateful workloads before its lease can be taken. The stall gate (`hostd/stallfence.go`) refuses their ingress and egress at exactly `FenceAfter` after the last successful heartbeat *left*, so a hung heartbeat delays only the undeploy, not the stop. `hostd.New` refuses a larger `FenceAfter`. |
| `mgmt.FenceMargin` (`mgmt/timing.go`) | 5 s | as above | §4: heartbeat round trip plus clock-rate drift. |
| `mgmt.NamespaceLeaseTTL` (`mgmt/types.go`) | 45 s | `≥ hostd.MaxFenceAfter + FenceMargin`; `> HostLeaseTTL` | A host dead to placement still holds its lease, so a deploy to another host gets `lease_held` (409) with a Retry-After, never a second holder. |
| `mgmt.HostLeaseTTL` (`mgmt/types.go`) | 10 s | `≥ 3 × hostd.DefaultHeartbeat`; `< NamespaceLeaseTTL` | One or two lost heartbeats must not make a host dead to placement. |
| `hostd.DefaultHeartbeat` (`hostd/timing_defaults.go`) | 1 s | as above | |
| `mgmt.DefaultReapInterval` (`mgmt/timing.go`) | 10 s | `2 × DefaultReapInterval < ReplicaLiveTTL` | The reaper tick refreshes this replica's registry row; a slow tick must not make a live replica look gone. |
| `mgmt.ReplicaLiveTTL` (`mgmt/replicas.go`) | 30 s | as above | |
| `mgmt.reapLeaseTicks` (`mgmt/reaper.go`) | 3 (× `ReapInterval`: 30 s by default) | `≥ 2`; `reapLeaseTicks × DefaultReapInterval ≤ ReplicaLiveTTL` | One replica reaps under the store lease `reaper`, renewed every tick: the lease must outlive a late tick, and a dead holder is replaced no later than its replica row goes stale. |
| `mgmt.dbClockSyncEvery` (`mgmt/storeclock.go`) | 5 s | `< MaxClockSyncAge` | §2: a healthy replica's clock status must not go stale between two samples. |
| `mgmt.MaxClockSyncAge`, `mgmt.MaxClockOffset` (`mgmt/storeclock.go`) | 30 s, 2 s | as above; `MaxClockOffset` has no partner | §2: status thresholds only; ownership decisions never use the local clock. |
| `mgmt.AuditTSPast`, `mgmt.AuditTSFuture` (`mgmt/audit_ingest_checks.go`) | 60 s, 5 s | `AuditTSPast ≥ NamespaceLeaseTTL + FenceMargin`; `AuditTSFuture ≥ FenceMargin` | #879: a host's audit record is indexed at its own `ts` only within this window of the store clock, and a host that lost an assignment writes about it at face value for `AuditTSPast`; outside, the record is kept with mgmt's note (`AuditIngest`). A host that kept its lease through a blip delivers records `NamespaceLeaseTTL` old legitimately, plus the host-to-mgmt clock allowance; a host's clock may run ahead by that allowance. |
| `mgmt.credentialMinLife` (`mgmt/timing.go`) | 15 s | `< KeyExpiry`; `< WarmKeyTakeMargin` | A key's credential is released to its host only with this much life left (`mintOne`, `adoptWarmKey`). |
| `mgmt.WarmKeyTakeMargin`, `mgmt.warmKeySafety`, `mgmt.DefaultWarmKeyTTL` (`mgmt/warmkeys.go`) | 60 s, 30 s, 30 min | `WarmKeyTakeMargin > credentialMinLife`; `DefaultWarmKeyTTL ≥ 2 × (WarmKeyTakeMargin + warmKeySafety)` | A warm key handed out is still releasable after the host fetches it; the default pool TTL passes `mgmt.New`'s own check. |
| `mgmt.DefaultDeviceDeleteDelay` (`mgmt/devicedelete_default.go`), `hostd.DefaultKillTombstone` (`hostd/timing_defaults.go`) | 8 s, 12 s | `DefaultDeviceDeleteDelay < DefaultKillTombstone` | #489: the killed node's tombstone answers `object_killed` only while its device exists. |
| `mgmt.DefaultDOFailoverInterval` (`mgmt/dofailover.go`) | 5 s | none | Bounds how soon after a lease expires a replicated workload is moved; the move itself waits for the lease. |
