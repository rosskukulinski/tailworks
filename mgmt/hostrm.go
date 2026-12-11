package mgmt

import "context"

// Removing a host whose workloads keep their Durable Objects in a bucket
// (ADR-056, issue #542, docs/do-replication.md).
//
// `tw host rm --force` (DELETE /v1/hosts/{id}?drain=true) kills what the
// host runs and drops its record. For a stateful workload whose DO storage
// is replicated that would be the wrong end: nothing on the host's disk is
// lost, yet the workload stops, and with the host gone the failover pass
// (dofailover.go) never looks at it again. So before killing anything,
// DeleteHost moves those workloads the way `tw host drain` does (DrainHost
// with replicatedOnly): to a host on the same bucket, at the next lease
// epoch. Everything else is killed as before.
//
// When such a workload can't move (no live host on its bucket, say), drain
// leaves it running on the host and reports it refused. DeleteHost does the
// same: it removes nothing and answers 409 host_workloads_unmoved, listing
// them. The host stays cordoned. Add a host on the bucket and retry, or
// undeploy the workload: its objects stay in the bucket.

// hostRmMoveReplicated moves hostID's replicated stateful workloads off it
// (see the file comment). It returns the moves, or host_workloads_unmoved
// when any of them stayed.
func (m *Mgmt) hostRmMoveReplicated(ctx context.Context, hostID, by string) ([]DrainMove, error) {
	res, err := m.DrainHost(ctx, hostID, DrainOptions{replicatedOnly: true}, by)
	if err != nil {
		return nil, err
	}
	if len(res.Refused) == 0 {
		return res.Moved, nil
	}
	e := errf(409, "host_workloads_unmoved", "host %s was not removed: %d of its workloads keep their Durable Objects in a bucket and could not move to another host on that bucket (%s: %s)",
		hostID, len(res.Refused), res.Refused[0].Workload, res.Refused[0].Message)
	e.Missing = map[string]any{"refused": res.Refused, "moved": res.Moved}
	return res.Moved, e
}
