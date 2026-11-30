package mgmt

import (
	"context"
	"errors"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// Pending approvals of a workload that moved (issue #565).
//
// A Workflow instance lives in its workload's DO storage on the host that
// ran it, and that storage doesn't move: after a move the instance is
// gone from the new copy, so its wait can't be decided there (`tw
// approve` goes to the current lease holder, which answers
// approval_not_pending). The old host still has the wait in its
// approvals.json, and discards it with the storage if the workload ever
// comes back (hostd/dostorage.go). Until then ListApprovals shows a
// pending approval only from the host that holds its workload's lease now;
// decided ones stay listed (history). An undeployed workload's pending
// approvals are hidden too, and come back if it is deployed again on the
// same host (its storage stays there, #577).

// approvalHolders caches lease holders for one ListApprovals call.
type approvalHolders struct {
	m      *Mgmt
	tenant string
	holder map[string]string // workload → lease holder ("" = none)
}

// listed reports whether host's approval a is shown.
func (hs *approvalHolders) listed(ctx context.Context, host string, a v1.Approval) bool {
	if a.Status != v1.ApprovalStatusPending {
		return true
	}
	h, ok := hs.holder[a.Workload]
	if !ok {
		l, err := hs.m.store.GetLease(ctx, LeaseName(hs.tenant, a.Workload))
		switch {
		case err == nil:
			h = l.Holder
		case errors.Is(err, ErrNotFound):
			h = ""
		default:
			return true // can't tell: show it, as before
		}
		if hs.holder == nil {
			hs.holder = map[string]string{}
		}
		hs.holder[a.Workload] = h
	}
	return h == host
}
