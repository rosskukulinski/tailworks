package ui

import (
	"strings"
	"testing"
)

func TestNavSection(t *testing.T) {
	for path, want := range map[string]string{
		"/ui/":                              "overview",
		"/ui/deployments":                   "deployments",
		"/ui/deployments/dep_1":             "deployments",
		"/ui/tenants/tn_1/workloads/w/logs": "deployments",
		"/ui/objects":                       "objects",
		"/ui/objects/obj_1":                 "objects",
		"/ui/objects/obj_1/logs":            "objects",
		"/ui/hosts":                         "hosts",
		"/ui/hosts/h1":                      "hosts",
		"/ui/tenants":                       "tenants",
		"/ui/tenants/tn_1":                  "tenants",
		"/ui/approvals":                     "approvals",
		"/ui/audit":                         "audit",
		"/ui/nope":                          "",
	} {
		if got := navSection(path); got != want {
			t.Errorf("navSection(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestListPages: the sidebar's Deployments, Hosts and Tenants items each
// land on a page listing them, with that item marked current; a detail
// page keeps its area marked and has breadcrumbs back to the list.
func TestListPages(t *testing.T) {
	h := serve(t, populatedAPI())
	for path, want := range map[string][]string{
		"/ui/deployments":       {`href="/ui/deployments" aria-current="page"`, `href="/ui/deployments/dep_1"`, "w-h1.t.ts.net"},
		"/ui/hosts":             {`href="/ui/hosts" aria-current="page"`, `href="/ui/hosts/h1"`, "tw-host-h1.t.ts.net"},
		"/ui/tenants":           {`href="/ui/tenants" aria-current="page"`, `href="/ui/tenants/tn_1"`, "t.ts.net"},
		"/ui/hosts/h1":          {`href="/ui/hosts" aria-current="page"`, `aria-label="Breadcrumb"`, `<a href="/ui/hosts">Hosts</a>`},
		"/ui/deployments/dep_1": {`href="/ui/deployments" aria-current="page"`, `<a href="/ui/deployments">Deployments</a>`, `class="btn" href="/ui/tenants/tn_1/workloads/w/logs"`},
		"/ui/":                  {`href="/ui/" aria-current="page"`, `class="tile" href="/ui/deployments"`, `href="/ui/hosts"`},
	} {
		w := get(t, h, path)
		body := w.Body.String()
		if w.Code != 200 {
			t.Fatalf("%s: %d\n%s", path, w.Code, body)
		}
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("%s: missing %s", path, s)
			}
		}
		if n := strings.Count(body, `aria-current="page"`); n != 1+strings.Count(body, `<span aria-current="page">`) {
			t.Errorf("%s: %d current nav items, want one", path, n)
		}
	}
}

// TestNavByRole: a tenant admin's sidebar has no Hosts item and /ui/hosts
// is refused; an approver's has only Approvals.
func TestNavByRole(t *testing.T) {
	f := populatedAPI()
	f.routes["GET /v1/whoami"] = map[string]any{"kind": "user", "login": "t@x", "admin": false, "actor": "t@x",
		"tenantGrants": []any{map[string]any{"tenants": []string{"tn_1"}, "actions": []string{"read"}}}}
	h := serve(t, f)
	body := get(t, h, "/ui/tenants").Body.String()
	if strings.Contains(body, `href="/ui/hosts"`) || !strings.Contains(body, `href="/ui/audit"`) || !strings.Contains(body, "Tenant admin") {
		t.Errorf("tenant admin sidebar:\n%s", body)
	}
	if w := get(t, h, "/ui/hosts"); w.Code != 403 {
		t.Errorf("tenant admin /ui/hosts: %d, want 403", w.Code)
	}

	f = populatedAPI()
	f.routes["GET /v1/whoami"] = map[string]any{"kind": "user", "login": "p@x", "admin": false, "actor": "p@x"}
	f.routes["GET /v1/approvals"] = pageOf()
	h = serve(t, f)
	w := get(t, h, "/ui/approvals")
	body = w.Body.String()
	for _, no := range []string{`href="/ui/objects"`, `href="/ui/audit"`, `href="/ui/tenants"`, "Workloads"} {
		if strings.Contains(body, no) {
			t.Errorf("approver sidebar has %s", no)
		}
	}
	if !strings.Contains(body, `href="/ui/approvals" aria-current="page"`) {
		t.Errorf("approver sidebar: %d\n%s", w.Code, body)
	}
}
