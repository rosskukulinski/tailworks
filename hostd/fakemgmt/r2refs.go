package fakemgmt

import (
	"encoding/json"
	"net/http"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/r2wire"
)

// r2Referenced is POST …/stores/r2/{name}/referenced (the R2 sweep,
// hostd/r2/sweep.go): which of the asked blob IDs the bucket's index
// names, folded from the in-memory journal as mgmt/r2refs.go does.
func (s *Server) r2Referenced(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	if s.journalDown(w) {
		return
	}
	want := map[string]bool{}
	for _, id := range body.IDs {
		want[id] = true
	}
	s.mu.Lock()
	st := s.stores[mgmtapi.LeaseName(r.PathValue("id"), r.PathValue("workload"))+"|r2|"+r.PathValue("name")]
	f := &r2wire.Refs{Want: want}
	var err error
	if st != nil {
		for _, e := range st.entries {
			if err = f.Add(e.data); err != nil {
				break
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		writeErr(w, 409, "version_skew", err.Error())
		return
	}
	refs := f.Referenced()
	out := []string{}
	for _, id := range body.IDs {
		if refs[id] {
			out = append(out, id)
			delete(refs, id)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"referenced": out})
}
