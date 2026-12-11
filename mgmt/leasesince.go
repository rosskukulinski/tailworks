package mgmt

// Where a lease's current run on its holder began (issue #565).
//
// A Durable Object's storage lives on its host's disk and doesn't move.
// When a workload moves back to a host that ran it before, that host's
// copy is from an older run: the newer copy's writes are on the other
// host. The host must start the workload's objects empty then, as on a
// host that never ran it, and not resume the old copy (Workflow
// instances, approvals, lock holders that users saw end with the move).
//
// The lease row keeps two columns for it: last_holder (the host that
// held the lease last; a release keeps it) and since_epoch (the epoch at
// which the lease came to that host from another one). Acquiring or
// moving the lease to the host that held it last keeps since_epoch, so an
// undeploy and a deploy again on the same host, a restart that re-acquires
// an expired lease, or a redeploy keep the run (and the storage, #577);
// any other holder starts a new run at the new epoch. Assignments send it
// as leaseSince: hostd discards local DO storage last written at an epoch
// below it (hostd/dostorage.go). 0 means not known (a lease from before
// the column): the host keeps its storage, as before.

// leaseSinceSQL is AcquireLease's since_epoch for the row it takes over at
// epoch next (an ON CONFLICT DO UPDATE expression).
func leaseSinceSQL(next string) string {
	return "CASE WHEN leases.last_holder = excluded.holder AND leases.last_holder <> '' THEN leases.since_epoch ELSE " + next + " END"
}
