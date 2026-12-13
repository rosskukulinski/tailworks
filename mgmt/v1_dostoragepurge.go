package mgmt

import (
	"net/http"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// PurgeWorkloadStorage is DELETE /v1/tenants/{id}/workloads/{workload}/storage
// (dostoragepurge.go, issue #834). The role gate checks the path's tenant.
func (a *v1api) PurgeWorkloadStorage(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, params v1.PurgeWorkloadStorageParams) {
	res, err := a.s.M.PurgeWorkloadStorage(r.Context(), id, workload, str(params.Reason), principalOf(r.Context()).Actor(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, res)
}
