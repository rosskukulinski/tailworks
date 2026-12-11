package mgmt

// Recovering a handed-over store from its retired journal, and deleting
// retired journals (ADR-060 I.13a and REC.16a).
//
// When a store hands over to replicated DO storage (storeretire.go), mgmt
// keeps its frozen journal for RetiredJournalKeep. Within that time
// `tw store recover <kind> <name> --from-journal` rebuilds the store from
// it, for a store whose bucket copy is lost or wrong: the store's object
// on the workload's host reads the retired journal (only it may, fenced
// to the lease holder), wipes its tables and replays the journal. The data
// is the store as it was at the hand-over. KV and D1 only: replaying an R2
// index would reset it, and a reset deletes the blobs of its current
// objects.
//
// After RetiredJournalKeep the reaper deletes the journal's entries, and
// recover answers store_journal_gone, pointing at mgmt backups.

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// RetiredJournalKeep is how long mgmt keeps a retired store journal: 7
// days while workerd's cluster mode is experimental (ADR-060 REC.16a).
const RetiredJournalKeep = 7 * 24 * time.Hour

// recoverableStoreKinds can be rebuilt from their retired journal.
var recoverableStoreKinds = map[string]bool{
	kvwire.Kind: true,
	storeKindD1: true,
}

func storeJournalGoneErr(st StoreInfo) error {
	at := ""
	if st.Retired != nil && st.Retired.JournalPurgedAt != 0 {
		at = " on " + time.UnixMilli(st.Retired.JournalPurgedAt).UTC().Format(time.RFC3339)
	}
	return errf(409, "store_journal_gone", "%s store %s of workload %s handed over to replicated DO storage, and mgmt deleted its retired journal%s (it keeps one for %s): there is nothing in mgmt to recover it from. A backup of mgmt's database from before then still holds it",
		st.Kind, st.Name, st.Workload, at, RetiredJournalKeep)
}

// ReadRetiredStore reads a store's journal like ReadStore, retired or
// not: for the store's object recovering from it. Hosts only (an epoch).
func (m *Mgmt) ReadRetiredStore(ctx context.Context, tenantID, workload, kind, name, hostID string, epoch *int64, after int64, limit int) (StoreJournalPage, error) {
	if epoch == nil {
		return StoreJournalPage{}, errf(400, "bad_request", "only the store's host reads a retired journal (give the lease epoch)")
	}
	return m.readStore(ctx, tenantID, workload, kind, name, hostID, epoch, after, limit, true)
}

// RecoverStore rebuilds a handed-over store from its retired journal, on
// the workload's host. by is the actor (audit).
func (m *Mgmt) RecoverStore(ctx context.Context, tenantID, workload, kind, name, by string) (StoreInfo, error) {
	st, err := m.GetStore(ctx, tenantID, workload, kind, name)
	if err != nil {
		return StoreInfo{}, err
	}
	if !recoverableStoreKinds[kind] {
		return StoreInfo{}, errf(400, "bad_request", "%s stores can't be recovered from their journal: only KV namespaces and D1 databases", kind)
	}
	if st.Retired == nil {
		return StoreInfo{}, errf(400, "bad_request", "%s store %s keeps its journal in mgmt (it never handed over to replicated DO storage): there is nothing to recover", kind, name)
	}
	if st.Retired.JournalPurgedAt != 0 {
		return StoreInfo{}, storeJournalGoneErr(st)
	}
	b, host, err := m.storeAdmin(ctx, tenantID, workload, kind, name, "recover", []byte("{}"))
	if err != nil {
		return StoreInfo{}, err
	}
	var r struct {
		Entries     int64 `json:"entries"`
		JournalHead int64 `json:"journalHead"`
	}
	json.Unmarshal(b, &r)
	m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "store_recover", ActingFor: by},
		map[string]any{"workload": st.Workload, "kind": kind, "name": name, "incarnation": st.Incarnation, "host": host,
			"retiredSeq": st.Retired.Seq, "retiredAt": st.Retired.At, "entries": r.Entries, "by": by})
	return m.GetStore(ctx, tenantID, workload, kind, name)
}

// purgeRetiredJournals deletes the retired journals past
// RetiredJournalKeep (the reaper calls it).
func (m *Mgmt) purgeRetiredJournals(ctx context.Context) {
	p, ok := m.store.(retiredJournalPurger)
	if !ok {
		return
	}
	now := m.now()
	sts, err := p.PurgeRetiredJournals(ctx, now.Add(-RetiredJournalKeep).UnixMilli(), now.UnixMilli())
	if err != nil {
		m.log.Warn("retired store journals not purged", "err", err)
		return
	}
	for _, st := range sts {
		m.audit(ctx, AuditRecord{TenantID: st.TenantID, Kind: "store_journal_purge"},
			map[string]any{"workload": st.Workload, "kind": st.Kind, "name": st.Name, "incarnation": st.Incarnation, "retiredSeq": st.Retired.Seq, "retiredAt": st.Retired.At})
		m.log.Info("deleted a retired store journal", "tenant", st.TenantID, "workload", st.Workload, "kind", st.Kind, "name", st.Name)
	}
}

func (a *v1api) RecoverStore(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, kind v1.StoreKind, name v1.StoreName) {
	st, err := a.s.M.RecoverStore(r.Context(), id, workload, kind, name, principalOf(r.Context()).Actor(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, st)
}
