package ui

import "net/http"

// The list pages behind the sidebar's Deployments, Hosts and Tenants items.
// The overview shows the same tables (layout.html "deptable", "hosttable",
// "tenanttable"); these pages give each area its own place to land.

type deploymentsData struct {
	base
	Deployments []deployment
	DepsHidden  hideToggle // stopped ones, hidden without ?all=1 (hidden.go)
	Errors      []string
}

func (u *ui) deploymentsList(w http.ResponseWriter, r *http.Request) {
	d := deploymentsData{base: u.base(r, "deployments")}
	deps, err := listAll[deployment](u, r, "/v1/deployments?latest=true&limit=500", 2000)
	if err != nil {
		d.Errors = append(d.Errors, "deployments: "+err.Error())
	}
	d.Deployments, d.DepsHidden = hideStoppedDeployments(deps, newHideToggle(r, "deployments"))
	u.render(w, 200, "deployments", d)
}

type hostsData struct {
	base
	Hosts  []host
	Errors []string
}

func (u *ui) hostsList(w http.ResponseWriter, r *http.Request) {
	d := hostsData{base: u.base(r, "hosts")}
	if !d.Who.Admin { // a tenant admin doesn't see hosts (as on the overview)
		u.fail(w, r, &apiError{Status: 403, Code: "forbidden", Message: "hosts are for tailworks admins"})
		return
	}
	var err error
	if d.Hosts, err = listAll[host](u, r, "/v1/hosts?limit=500", 2000); err != nil {
		d.Errors = append(d.Errors, "hosts: "+err.Error())
	}
	u.render(w, 200, "hosts", d)
}

type tenantsData struct {
	base
	Tenants []tenant
	Errors  []string
}

func (u *ui) tenantsList(w http.ResponseWriter, r *http.Request) {
	d := tenantsData{base: u.base(r, "tenants")}
	var err error
	if d.Tenants, err = listAll[tenant](u, r, "/v1/tenants?limit=500", 2000); err != nil {
		d.Errors = append(d.Errors, "tenants: "+err.Error())
	}
	u.render(w, 200, "tenants", d)
}
