package mgmt

// An R2 bucket's index handed over to replicated DO storage (ADR-060 step
// 5a): mgmt's journal of it is retired, so its two readers in mgmt ask the
// index's Store object on the workload's host (hostd /v1/store-admin, the
// kind's adminOps in hostd/gen/js/store-r2.js) instead of folding the
// journal.
//
//   - `tw r2 object ls` (ListR2Objects).
//   - The R2 blob sweep's "which of these blobs are referenced"
//     (R2ReferencedBlobs). If the holder can't answer, the sweep gets an
//     error and skips the bucket whole (hostd/r2/sweep.go): nothing is
//     deleted on a failed question.

import (
	"context"
	"encoding/json"

	"github.com/rosskukulinski/tailworks/internal/r2wire"
)

// r2ListHolderMax bounds one listing through the holder when the caller
// sets no limit.
const r2ListHolderMax = 10001

func (m *Mgmt) listR2Holder(ctx context.Context, tenantID, workload, name, prefix, after string, limit int) ([]r2wire.Object, error) {
	if limit <= 0 || limit > r2ListHolderMax {
		limit = r2ListHolderMax
	}
	arg, _ := json.Marshal(map[string]any{"prefix": prefix, "after": after, "limit": limit})
	b, _, err := m.storeAdmin(ctx, tenantID, workload, r2wire.Kind, name, "objects", arg)
	if err != nil {
		return nil, err
	}
	out := []r2wire.Object{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, errf(503, "store_unavailable", "the bucket's host answered a malformed listing")
	}
	return out, nil
}

func (m *Mgmt) r2ReferencedHolder(ctx context.Context, tenantID, workload, name string, ids []string) ([]string, error) {
	arg, _ := json.Marshal(map[string]any{"ids": ids})
	b, _, err := m.storeAdmin(ctx, tenantID, workload, r2wire.Kind, name, "referenced", arg)
	if err != nil {
		return nil, err
	}
	var r struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, errf(503, "store_unavailable", "the bucket's host answered a malformed reference list")
	}
	seen := make(map[string]bool, len(r.IDs))
	for _, id := range r.IDs {
		seen[id] = true
	}
	out := []string{}
	for _, id := range ids { // in the order asked, once each
		if seen[id] {
			out = append(out, id)
			delete(seen, id)
		}
	}
	return out, nil
}
