package mgmt

import (
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
)

// TestTimingRelations asserts every ordering the platform's timing
// constants must keep (ADR-028 "Timing relations"; issue #900). The
// constants stay with the code that uses them, in hostd and mgmt; this is
// the one place their relations are checked, so a constant changed alone
// fails here with the name of the one that must move with it.
func TestTimingRelations(t *testing.T) {
	t.Parallel()
	must := func(holds bool, format string, args ...any) {
		t.Helper()
		if !holds {
			t.Errorf("timing relation broken: "+format, args...)
		}
	}

	// Fence and lease (ADR-028 §3–4): a host has stopped serving its
	// stateful workloads before mgmt can hand its lease to another host.
	// hostd.New refuses a FenceAfter above MaxFenceAfter.
	must(hostd.DefaultFenceAfter <= hostd.MaxFenceAfter,
		"hostd.DefaultFenceAfter %v must be ≤ hostd.MaxFenceAfter %v", hostd.DefaultFenceAfter, hostd.MaxFenceAfter)
	must(hostd.DefaultFenceAfter+FenceMargin < NamespaceLeaseTTL,
		"hostd.DefaultFenceAfter %v + mgmt.FenceMargin %v must be < mgmt.NamespaceLeaseTTL %v", hostd.DefaultFenceAfter, FenceMargin, NamespaceLeaseTTL)
	must(hostd.MaxFenceAfter+FenceMargin <= NamespaceLeaseTTL,
		"hostd.MaxFenceAfter %v + mgmt.FenceMargin %v must be ≤ mgmt.NamespaceLeaseTTL %v", hostd.MaxFenceAfter, FenceMargin, NamespaceLeaseTTL)

	// Host liveness: placement calls a host dead after HostLeaseTTL without
	// a heartbeat. That must hold several heartbeat periods, so one or two
	// lost heartbeats don't flap it, and stay below the namespace lease, so
	// a dead host's lease is still held and a deploy elsewhere gets
	// lease_held (409) rather than a second holder.
	must(3*hostd.DefaultHeartbeat <= HostLeaseTTL,
		"3 × hostd.DefaultHeartbeat %v must be ≤ mgmt.HostLeaseTTL %v", hostd.DefaultHeartbeat, HostLeaseTTL)
	must(HostLeaseTTL < NamespaceLeaseTTL,
		"mgmt.HostLeaseTTL %v must be < mgmt.NamespaceLeaseTTL %v", HostLeaseTTL, NamespaceLeaseTTL)

	// Replica liveness: the reaper tick refreshes this replica's registry
	// row, so a slow tick must not make a live replica look gone.
	must(2*DefaultReapInterval < ReplicaLiveTTL,
		"2 × mgmt.DefaultReapInterval %v must be < mgmt.ReplicaLiveTTL %v", DefaultReapInterval, ReplicaLiveTTL)

	// Store clock (ADR-028 §2): a healthy replica's clock status must not
	// go stale between two routine samples.
	must(dbClockSyncEvery < MaxClockSyncAge,
		"mgmt.dbClockSyncEvery %v must be < mgmt.MaxClockSyncAge %v", dbClockSyncEvery, MaxClockSyncAge)

	// Auth keys: a credential is released to its host only with
	// credentialMinLife left, so a key must outlive that, and a warm key
	// handed out with WarmKeyTakeMargin left must still be releasable after
	// the host fetches it. The default pool TTL must pass New's own check.
	must(KeyExpiry > credentialMinLife,
		"mgmt.KeyExpiry %v must be > mgmt.credentialMinLife %v", KeyExpiry, credentialMinLife)
	must(WarmKeyTakeMargin > credentialMinLife,
		"mgmt.WarmKeyTakeMargin %v must be > mgmt.credentialMinLife %v", WarmKeyTakeMargin, credentialMinLife)
	must(DefaultWarmKeyTTL >= 2*(WarmKeyTakeMargin+warmKeySafety),
		"mgmt.DefaultWarmKeyTTL %v must be ≥ 2 × (mgmt.WarmKeyTakeMargin %v + mgmt.warmKeySafety %v)", DefaultWarmKeyTTL, WarmKeyTakeMargin, warmKeySafety)

	// Mint outcome (#1053, mintundo.go): the landed check gets at least one
	// retry within its budget, and a reconcile that times out every read
	// still settles or gives up before the key it may leave behind expires,
	// so its error line names a key that still exists.
	must(mintReadBackoff < mintFinishTimeout,
		"mgmt.mintReadBackoff %v must be < mgmt.mintFinishTimeout %v", mintReadBackoff, mintFinishTimeout)
	var reconcileWorst time.Duration
	for i, b := 0, mintReconcileBackoff; i < mintReconcileAttempts; i, b = i+1, min(2*b, mintReconcileMaxBackoff) {
		reconcileWorst += b + mintFinishTimeout
	}
	must(reconcileWorst < KeyExpiry,
		"a mint reconcile's worst case %v (mgmt.mintReconcileAttempts %d reads) must be < mgmt.KeyExpiry %v", reconcileWorst, mintReconcileAttempts, KeyExpiry)

	// Kill tiers (#489): the device is deleted while the host's tombstone
	// still answers object_killed; once the device is gone it can't.
	must(DefaultDeviceDeleteDelay < hostd.DefaultKillTombstone,
		"mgmt.DefaultDeviceDeleteDelay %v must be < hostd.DefaultKillTombstone %v", DefaultDeviceDeleteDelay, hostd.DefaultKillTombstone)

	// Reaper lease (issue #899): one replica reaps under the store lease
	// "reaper", renewed every tick. The lease must outlive a tick that runs
	// late, and a dead holder must be replaced no later than its replica
	// row goes stale, so reaping resumes elsewhere by the time
	// replicas.live drops.
	must(reapLeaseTicks >= 2,
		"mgmt.reapLeaseTicks %d must be ≥ 2 (the lease must outlive a late tick)", reapLeaseTicks)
	must(reapLeaseTicks*DefaultReapInterval <= ReplicaLiveTTL,
		"mgmt.reapLeaseTicks %d × mgmt.DefaultReapInterval %v must be ≤ mgmt.ReplicaLiveTTL %v", reapLeaseTicks, DefaultReapInterval, ReplicaLiveTTL)

	// Audit ingest (issue #879): a host's record is indexed at its own ts
	// only within [now − AuditTSPast, now + AuditTSFuture] of the store
	// clock, and a host that lost an assignment writes about it at face
	// value for AuditTSPast. A host that kept its lease through a blip
	// delivers records NamespaceLeaseTTL old legitimately, plus the
	// host-to-mgmt clock allowance; a host's clock may run ahead by that
	// allowance.
	must(AuditTSPast >= NamespaceLeaseTTL+FenceMargin,
		"mgmt.AuditTSPast %v must be ≥ mgmt.NamespaceLeaseTTL %v + mgmt.FenceMargin %v", AuditTSPast, NamespaceLeaseTTL, FenceMargin)
	must(AuditTSFuture >= FenceMargin,
		"mgmt.AuditTSFuture %v must be ≥ mgmt.FenceMargin %v", AuditTSFuture, FenceMargin)
}
