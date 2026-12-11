package mgmt

// Retiring a platform store's journal (ADR-060, I.11 and I.12).
//
// In a workload whose DO storage is replicated to the operator's bucket
// (ADR-056), a KV or D1 store's own DO storage is already a durable copy.
// Its store object, once caught up with the journal, retires the journal
// here: from then on mgmt refuses appends and reads (store_replicated), so
// the frozen journal is never replayed into a stale copy on a host without
// the bucket. A store object that meets store_replicated refuses reads and
// writes rather than serve what it has (hostd/gen/js/store.js).
//
// Retire is conditional on the head (like an append), fenced to the lease
// holder, and audited. It raises the database's minimum tw-mgmt version
// (REC.17), and is refused while an older tw-mgmt replica is live, since
// such a replica doesn't know retired journals.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
	"github.com/rosskukulinski/tailworks/internal/r2wire"
	"github.com/rosskukulinski/tailworks/internal/version"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// StoreRetired records a store's journal handed over to replicated DO
// storage: the head it froze at, when, and by which host.
type StoreRetired struct {
	Seq  int64  `json:"seq"`
	At   int64  `json:"at"`
	Host string `json:"host,omitempty"`

	// JournalPurgedAt: when mgmt deleted the retired journal's entries
	// (storerecover.go; 0 = kept, so `tw store recover` can use it).
	JournalPurgedAt int64 `json:"journalPurgedAt,omitempty"`
}

// storeKindD1 is the D1 store kind (hostd/gen/js/store-d1.js).
const storeKindD1 = "d1"

// replicableStoreKinds keep their data in replicated DO storage once
// retired. The R2 index joined in ADR-060 step 5a: `tw r2 object ls` and
// the R2 blob sweep then ask the holder (r2holder.go).
var replicableStoreKinds = map[string]bool{
	kvwire.Kind: true,
	r2wire.Kind: true,
	storeKindD1: true,
}

// storeReplicatedErr is the refusal of a retired store's journal.
func storeReplicatedErr(st StoreInfo) error {
	at := ""
	if st.Retired != nil {
		at = " since " + time.UnixMilli(st.Retired.At).UTC().Format(time.RFC3339)
	}
	return errf(409, "store_replicated", "%s store %s of workload %s is replicated with the workload's Durable Object storage%s (ADR-060): mgmt's journal of it is retired and can't be read or written. It is served only where the workload runs with its DO bucket; on a host without the bucket it stays unavailable rather than serve old data (docs/do-replication.md)",
		st.Kind, st.Name, st.Workload, at)
}

// RetireStore retires a store's journal at its head (after) and
// incarnation, for the host holding the workload's lease at epoch.
func (m *Mgmt) RetireStore(ctx context.Context, tenantID, workload, kind, name, hostID string, epoch *int64, after int64, inc string) (StoreInfo, error) {
	sj, err := m.storeJournal()
	if err != nil {
		return StoreInfo{}, err
	}
	rj, ok := m.store.(storeRetireJournal)
	if !ok {
		return StoreInfo{}, errf(501, "internal", "this mgmt store can't retire store journals")
	}
	scope, err := m.storeScope(ctx, tenantID, workload, kind, name)
	if err != nil {
		return StoreInfo{}, err
	}
	what := kind + "/" + name
	if epoch == nil && hostID != "" {
		return StoreInfo{}, errf(400, "bad_request", "a host must give the epoch of the lease it holds")
	}
	if err := m.fenceStore(ctx, tenantID, workload, hostID, epoch, what); err != nil {
		return StoreInfo{}, err
	}
	if !replicableStoreKinds[kind] {
		return StoreInfo{}, errf(409, "store_not_replicable", "%s stores keep their journal in mgmt (ADR-060): only KV, D1 and R2 indexes move to replicated DO storage", kind)
	}
	if scope != workload {
		return StoreInfo{}, errf(409, "store_not_replicable", "store %s belongs to replica group %s: replicas share it through mgmt's journal (ADR-060 I.16)", what, scope)
	}
	if reps, err := m.replicasOf(ctx, tenantID, scope); err != nil {
		return StoreInfo{}, err
	} else if len(reps) > 0 {
		return StoreInfo{}, errf(409, "store_not_replicable", "workload %s has %d replicas: they share store %s through mgmt's journal (ADR-060 I.16)", scope, len(reps), what)
	}
	if inc == "" || after < 0 {
		return StoreInfo{}, errf(400, "bad_request", "a retire names the incarnation and head the store object has applied")
	}
	if old := m.olderLiveReplica(ctx); old != "" {
		return StoreInfo{}, errf(503, "store_unavailable", "a tw-mgmt replica older than this one (%s) is live, and it would still serve store %s's journal; the store keeps journaling and retries after the upgrade", old, what)
	}
	st, retired, err := rj.RetireStore(ctx, tenantID, scope, kind, name, inc, after, hostID, m.now().UnixMilli(), StoreBinaryVersion)
	switch {
	case errors.Is(err, ErrNotFound):
		return StoreInfo{}, errf(404, "unknown_store", "workload %s has no %s store %q", workload, kind, name)
	case errors.Is(err, errStorePinned):
		return StoreInfo{}, errf(409, "store_not_replicable", "store %s was rebuilt into mgmt's journal and is pinned there (`tw store rejournal`); `tw store rejournal %s %s --release` lets it hand over again", what, kind, name)
	case errors.Is(err, errStoreConflict):
		cur, _ := sj.GetStore(ctx, tenantID, scope, kind, name)
		if cur.Retired != nil {
			return StoreInfo{}, storeReplicatedErr(cur) // retired at another head: not this caller's to retry
		}
		return StoreInfo{}, errf(409, "store_conflict", "store %s moved past %d (or was recreated): catch up and retry", what, after)
	case err != nil:
		return StoreInfo{}, err
	}
	if retired {
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "store_retire", ActingFor: "host:" + hostID},
			map[string]any{"workload": scope, "kind": kind, "name": name, "incarnation": st.Incarnation, "seq": st.Retired.Seq, "host": hostID})
	}
	return st, nil
}

// olderLiveReplica names a live tw-mgmt replica running a release older
// than this one ("" = none, or this is a dev build).
func (m *Mgmt) olderLiveReplica(ctx context.Context) string {
	self, err := version.Parse(m.Version())
	if err != nil || version.IsDev(m.Version()) {
		return ""
	}
	rs, err := m.store.ListReplicas(ctx)
	if err != nil {
		return ""
	}
	now := m.now()
	for _, r := range rs {
		if r.ID == m.replicaID || r.LastSeen == 0 || now.Sub(time.UnixMilli(r.LastSeen)) > ReplicaLiveTTL {
			continue
		}
		if v, err := version.Parse(r.Version); err == nil && v.Compare(self) < 0 {
			return r.ID + " " + r.Version
		}
	}
	return ""
}

func (a *v1api) RetireStoreJournal(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, kind v1.StoreKind, name v1.StoreName, params v1.RetireStoreJournalParams) {
	var body struct {
		After       *int64 `json:"after"`
		Incarnation string `json:"incarnation"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, r, err)
		return
	}
	if body.After == nil {
		writeErr(w, r, errf(400, "bad_request", "after is required"))
		return
	}
	st, err := a.s.M.RetireStore(r.Context(), id, workload, kind, name, hostOf(r), params.Epoch, *body.After, body.Incarnation)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, st)
}
