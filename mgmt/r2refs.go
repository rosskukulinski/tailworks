package mgmt

// The R2 sweep (ADR-036, docs/r2.md): a host with the fs backend asks
// which of the blobs it holds for a bucket the bucket's index still
// names, and deletes the rest (hostd/r2/sweep.go). The host names the
// IDs and learns only which of them are referenced, so the call needs no
// lease: it tells a host nothing about blobs it doesn't already hold.

import (
	"context"
	"errors"
	"net/http"

	"github.com/rosskukulinski/tailworks/internal/r2wire"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// r2RefsMaxIDs bounds one question (the spec's maxItems).
const r2RefsMaxIDs = 10000

// R2ReferencedBlobs returns the IDs of ids that bucket name's index names
// (a live object's blob or a part of an unfinished upload), in the order
// given. A bucket with no store names nothing.
func (m *Mgmt) R2ReferencedBlobs(ctx context.Context, tenantID, workload, name string, ids []string) ([]string, error) {
	if len(ids) > r2RefsMaxIDs {
		return nil, errf(400, "bad_request", "at most %d blob IDs per call", r2RefsMaxIDs)
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !r2BlobIDOK(id) {
			return nil, errf(400, "bad_request", "bad blob ID %q", id)
		}
		want[id] = true
	}
	st, err := m.GetStore(ctx, tenantID, workload, r2wire.Kind, name)
	if e := (*Error)(nil); errors.As(err, &e) && e.Code == "unknown_store" {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if st.Retired != nil {
		return m.r2ReferencedHolder(ctx, tenantID, workload, name, ids) // r2holder.go
	}
	f := &r2wire.Refs{Want: want}
	var seq int64
	for {
		p, err := m.ReadStore(ctx, tenantID, workload, r2wire.Kind, name, "", nil, seq, 0)
		if err != nil {
			return nil, err
		}
		if p.Incarnation != st.Incarnation {
			return nil, errf(409, "store_conflict", "R2 bucket %s was deleted or recreated during the read; retry", name)
		}
		for _, e := range p.Entries {
			if err := f.Add(e.Data); err != nil {
				if errors.Is(err, r2wire.ErrNewer) {
					return nil, errf(409, "version_skew", "R2 bucket %s: %v", name, err)
				}
				return nil, errf(500, "internal", "R2 bucket %s seq %d: %v", name, e.Seq, err)
			}
			seq = e.Seq
		}
		if !p.More || len(p.Entries) == 0 {
			break
		}
	}
	refs := f.Referenced()
	out := []string{}
	for _, id := range ids {
		if refs[id] {
			out = append(out, id)
			delete(refs, id) // once each
		}
	}
	return out, nil
}

// r2BlobIDOK: 32 lowercase hex characters (hostd/r2.NewID).
func r2BlobIDOK(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ---- /v1 handler ----

func (a *v1api) R2ReferencedBlobs(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, name v1.StoreName) {
	w.Header().Set("Cache-Control", "no-store")
	var body v1.R2BlobRefsQuery
	if err := readJSON(r, &body); err != nil {
		writeErr(w, r, err)
		return
	}
	refs, err := a.s.M.R2ReferencedBlobs(r.Context(), id, workload, name, body.Ids)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, v1.R2BlobRefs{Referenced: refs})
}
