package fakemgmt

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// Retired store journals (mgmt/storeretire.go, ADR-060): a retired store's
// journal answers 409 store_replicated to reads and appends.

// retireJournal is POST …/stores/{kind}/{name}/retire: conditional on the
// head and incarnation, fenced, KV and D1 only.
func (s *Server) retireJournal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		After       *int64 `json:"after"`
		Incarnation string `json:"incarnation"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || body.After == nil || body.Incarnation == "" {
		writeErr(w, 400, "bad_request", "bad retire")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.fenceStore(w, r) {
		return
	}
	if k := r.PathValue("kind"); k != "kv" && k != "d1" && k != "r2" {
		writeErr(w, 409, "store_not_replicable", k+" stores keep their journal")
		return
	}
	st := s.stores[storeKey(r)]
	if st == nil {
		writeErr(w, 404, "unknown_store", "no such store")
		return
	}
	if st.retired == 0 && (st.inc != body.Incarnation || st.head != *body.After) {
		writeErr(w, 409, mgmtapi.CodeStoreConflict, "the journal moved")
		return
	}
	if st.retired == 0 {
		st.retired = time.Now().UnixMilli()
	}
	writeJSON(w, 200, map[string]any{"incarnation": st.inc, "head": st.head, "retired": map[string]any{"seq": st.head, "at": st.retired}})
}

// RetireStore marks a store's journal retired, as its store object's
// retire would (tests: a host without the bucket meeting a retired store).
func (s *Server) RetireStore(tenantID, workload, kind, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stores[mgmtapi.LeaseName(tenantID, workload)+"|"+kind+"|"+name]
	if st == nil {
		return false
	}
	st.retired = time.Now().UnixMilli()
	return true
}

// journalRetired answers 409 store_replicated for a retired store. Called
// with s.mu held.
func journalRetired(w http.ResponseWriter, st *fakeStore) bool {
	if st == nil || st.retired == 0 {
		return false
	}
	writeErr(w, 409, mgmtapi.CodeStoreReplicated, "store "+st.kind+"/"+st.name+" is replicated with the workload's DO storage; its journal is retired")
	return true
}
