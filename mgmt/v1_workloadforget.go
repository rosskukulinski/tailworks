package mgmt

import (
	"net/http"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// ForgetWorkload is DELETE /v1/tenants/{id}/workloads/{workload}
// (workloadforget.go, issue #840). The role gate checks the path's tenant.
func (a *v1api) ForgetWorkload(w http.ResponseWriter, r *http.Request, id v1.TenantID, workload v1.WorkloadName, params v1.ForgetWorkloadParams) {
	res, err := a.s.M.ForgetWorkload(r.Context(), id, workload, str(params.Reason), principalOf(r.Context()).Actor(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, 200, res)
}
