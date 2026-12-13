package mgmt

// Rebuilding a handed-over store's journal from its live copy (ADR-060
// I.13): the way back from replicated DO storage to mgmt's journal, before
// the DO bucket is turned off.
//
// `tw store rejournal <kind> <name>` asks the store's object on the
// workload's host to snapshot its tables as journal entries. The object
// writes them to a new incarnation through the host-only
// …/rejournal-host (begin, append in chunks, commit); the commit swaps
// the new journal in, un-retires the store and pins it to journaling, so
// it doesn't hand over again. The object then journals as before, and a
// host without the bucket rebuilds the store from mgmt's journal. The
// object holds its write lock throughout, so no write falls between the
// snapshot and the commit. `--release` removes the pin.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// storeRejournalHostPattern is the rebuild's host route (its appends get
// the journal append's body limit, v1.go).
const storeRejournalHostPattern = "POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/rejournal-host"

// StoreRejournalResult is …/rejournal-host's answer.
type StoreRejournalResult struct {
	Incarnation string `json:"incarnation"`
	Head        int64  `json:"head"`
}

func (m *Mgmt) rejournalJournal() (storeRejournalJournal, error) {
	rj, ok := m.store.(storeRejournalJournal)
	if !ok {
		return nil, errf(501, "internal", "this mgmt store can't rebuild store journals")
	}
	return rj, nil
}

// RejournalStoreHost runs one phase of a rebuild for the store's object on
// the lease holder: "begin", "append" (entries, under incarnation inc) or
// "commit".
func (m *Mgmt) RejournalStoreHost(ctx context.Context, tenantID, workload, kind, name, hostID string, epoch *int64, phase, inc string, entries []StoreEntryIn) (StoreRejournalResult, error) {
	rj, err := m.rejournalJournal()
	if err != nil {
		return StoreRejournalResult{}, err
	}
	scope, err := m.storeScope(ctx, tenantID, workload, kind, name)
	if err != nil {
		return StoreRejournalResult{}, err
	}
	what := kind + "/" + name
	if epoch == nil && hostID != "" {
		return StoreRejournalResult{}, errf(400, "bad_request", "a host must give the epoch of the lease it holds")
	}
	if err := m.fenceStore(ctx, tenantID, workload, hostID, epoch, what); err != nil {
		return StoreRejournalResult{}, err
	}
	mapErr := func(err error) error {
		switch {
		case errors.Is(err, ErrNotFound):
			return errf(404, "unknown_store", "workload %s has no %s store %q", workload, kind, name)
		case errors.Is(err, errStoreNotRetired):
			return errf(400, "bad_request", "store %s keeps its journal in mgmt: there is nothing to rebuild", what)
		case errors.Is(err, errStoreConflict):
			return errf(409, "store_conflict", "store %s: no rebuild under incarnation %q is in progress (another one started?); start again", what, inc)
		case errors.Is(err, errStoreFull):
			return errf(400, "store_limit", "store %s would exceed %d bytes", what, StoreMaxBytes)
		}
		return err
	}
	switch phase {
	case "begin":
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return StoreRejournalResult{}, err
		}
		newInc := newID("si_")
		if err := m.custody.Put(ctx, storeKeyCustodyName(tenantID, newInc), key); err != nil {
			return StoreRejournalResult{}, fmt.Errorf("custody: %w", err)
		}
		stale, err := rj.RejournalBegin(ctx, tenantID, scope, kind, name, newInc)
		if err != nil {
			m.custody.Delete(ctx, storeKeyCustodyName(tenantID, newInc))
			return StoreRejournalResult{}, mapErr(err)
		}
		storeKeys.Store(newInc, key)
		if stale != "" {
			storeKeys.Delete(stale)
			m.custody.Delete(ctx, storeKeyCustodyName(tenantID, stale))
		}
		return StoreRejournalResult{Incarnation: newInc}, nil
	case "append":
		if len(entries) == 0 || len(entries) > StoreAppendMaxEntries {
			return StoreRejournalResult{}, errf(400, "bad_request", "an append has 1 to %d entries", StoreAppendMaxEntries)
		}
		total := 0
		for _, e := range entries {
			if len(e.Data) > StoreEntryMaxBytes || len(e.CKey) > StoreCKeyMaxBytes {
				return StoreRejournalResult{}, errf(400, "store_limit", "a store entry is at most %d bytes, a compaction key %d", StoreEntryMaxBytes, StoreCKeyMaxBytes)
			}
			total += len(e.Data)
		}
		if total > StoreAppendMaxBytes {
			return StoreRejournalResult{}, errf(400, "store_limit", "an append is at most %d bytes (got %d)", StoreAppendMaxBytes, total)
		}
		if err := checkStoreEntries(kind, entries); err != nil { // stores_kvcheck.go
			return StoreRejournalResult{}, err
		}
		key, err := m.storeKey(ctx, tenantID, inc)
		if err != nil {
			return StoreRejournalResult{}, mapErr(errStoreConflict)
		}
		in := make([]storeEntryIn, len(entries))
		for i, e := range entries {
			in[i] = storeEntryIn{CKey: storeCKey(key, e.CKey), Data: e.Data}
		}
		head, err := rj.RejournalAppend(ctx, tenantID, scope, kind, name, inc, in, func(seq int64, data []byte) ([]byte, error) {
			return sealStoreEntry(key, inc, seq, data)
		})
		if err != nil {
			return StoreRejournalResult{}, mapErr(err)
		}
		return StoreRejournalResult{Incarnation: inc, Head: head}, nil
	case "commit":
		old, st, err := rj.RejournalCommit(ctx, tenantID, scope, kind, name, inc, StoreMaxBytes, m.now().UnixMilli())
		if err != nil {
			return StoreRejournalResult{}, mapErr(err)
		}
		storeKeys.Delete(old)
		if err := m.custody.Delete(ctx, storeKeyCustodyName(tenantID, old)); err != nil {
			m.log.Warn("store rejournaled, but its old data key is still in custody", "incarnation", old, "err", err)
		}
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "store_rejournal", ActingFor: "host:" + hostID},
			map[string]any{"workload": scope, "kind": kind, "name": name, "incarnation": st.Incarnation, "previous": old, "head": st.Head, "host": hostID})
		return StoreRejournalResult{Incarnation: st.Incarnation, Head: st.Head}, nil
	}
	return StoreRejournalResult{}, errf(400, "bad_request", "phase must be begin, append or commit")
}

// RejournalStore rebuilds a handed-over store's journal from its live copy
// on the workload's host and pins it to journaling, or (release) removes
// the pin. by is the actor (audit).
func (m *Mgmt) RejournalStore(ctx context.Context, tenantID, workload, kind, name string, release bool, by string) (StoreInfo, error) {
	rj, err := m.rejournalJournal()
	if err != nil {
		return StoreInfo{}, err
	}
	st, err := m.GetStore(ctx, tenantID, workload, kind, name)
	if err != nil {
		return StoreInfo{}, err
	}
	if !replicableStoreKinds[kind] {
		return StoreInfo{}, errf(400, "bad_request", "%s stores always keep their journal in mgmt", kind)
	}
	if release {
		if st.JournalPinnedAt == 0 {
			return st, nil
		}
		st, err := rj.SetJournalPinned(ctx, tenantID, st.Workload, kind, name, 0)
		if err != nil {
			return StoreInfo{}, err
		}
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "store_rejournal_release", ActingFor: by},
			map[string]any{"workload": st.Workload, "kind": kind, "name": name, "incarnation": st.Incarnation, "by": by})
		return st, nil
	}
	if st.Retired == nil {
		return StoreInfo{}, errf(400, "bad_request", "%s store %s keeps its journal in mgmt already: there is nothing to rebuild", kind, name)
	}
	if _, _, err := m.storeAdmin(ctx, tenantID, workload, kind, name, "rejournal", []byte("{}")); err != nil {
		return StoreInfo{}, err
	}
	return m.GetStore(ctx, tenantID, workload, kind, name)
}

func (a *v1api) RejournalStore(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, kind v1.StoreKind, name v1.StoreName) {
	var body struct {
		Release bool `json:"release"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			writeErr(w, r, errf(400, "bad_request", "body: %v", err))
			return
		}
	}
	st, err := a.s.M.RejournalStore(r.Context(), id, workload, kind, name, body.Release, principalOf(r.Context()).Actor(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, st)
}

func (a *v1api) RejournalStoreHost(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, kind v1.StoreKind, name v1.StoreName, params v1.RejournalStoreHostParams) {
	var body struct {
		Phase       string         `json:"phase"`
		Incarnation string         `json:"incarnation"`
		Entries     []StoreEntryIn `json:"entries"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, r, err)
		return
	}
	res, err := a.s.M.RejournalStoreHost(r.Context(), id, workload, kind, name, hostOf(r), params.Epoch, body.Phase, body.Incarnation, body.Entries)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, res)
}
