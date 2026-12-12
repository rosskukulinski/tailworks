package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// hiddenAPI: a tenant with one running and one undeployed (stopped)
// workload, and one live and one killed object. /v1/objects applies the
// state filter, as mgmt does.
func hiddenAPI() *fakeAPI {
	f := populatedAPI()
	now := time.Now().UnixMilli()
	dep := func(id, workload, status string) map[string]any {
		return map[string]any{"deploymentID": id, "tenantID": "tn_1", "workload": workload, "host": "h1", "epoch": 1, "status": status, "createdAt": now - 1000}
	}
	f.routes["GET /v1/deployments"] = pageOf(dep("dep_up", "upapp", "running"), dep("dep_gone", "goneapp", "stopped"))
	obj := func(id, host, status string) map[string]any {
		return map[string]any{"objectID": id, "tenantID": "tn_1", "workload": "upapp", "namespace": "A", "objectName": id, "hostname": host,
			"root": id, "status": status, "createdAt": now - 500, "updatedAt": now - 500, "lineage": []string{id}}
	}
	objs := []map[string]any{obj("obj_live", "live-host", "ready"), obj("obj_killed", "killed-host", "killed")}
	f.routes["GET /v1/objects"] = rawBody(func(r *http.Request) (string, string) {
		states := r.URL.Query()["state"]
		items := []any{}
		for _, o := range objs {
			if len(states) == 0 || slices.Contains(states, o["status"].(string)) {
				items = append(items, o)
			}
		}
		b, _ := json.Marshal(pageOf(items...))
		return "application/json", string(b)
	})
	return f
}

// TestHideStoppedAndKilled (#839): the overview, tenant and objects pages
// leave out stopped deployments and killed objects unless ?all=1, link to
// the other view, and say how many rows they hid.
func TestHideStoppedAndKilled(t *testing.T) {
	api := hiddenAPI()
	h := serve(t, api)
	for _, p := range []string{"/ui/", "/ui/tenants/tn_1"} {
		body := get(t, h, p).Body.String()
		for _, want := range []string{"upapp", "live-host", "1 stopped hidden", "1 killed hidden", `href="` + p + `?all=1#deployments"`, `href="` + p + `?all=1#objects"`, "Show stopped and killed"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", p, want)
			}
		}
		for _, gone := range []string{"goneapp", "killed-host"} {
			if strings.Contains(body, gone) {
				t.Errorf("%s lists %q by default", p, gone)
			}
		}
		all := get(t, h, p+"?all=1").Body.String()
		for _, want := range []string{"upapp", "goneapp", "live-host", "killed-host", `href="` + p + `#deployments"`, "Hide stopped and killed"} {
			if !strings.Contains(all, want) {
				t.Errorf("%s?all=1 lacks %q", p, want)
			}
		}
		if strings.Contains(all, " hidden") {
			t.Errorf("%s?all=1 says rows are hidden", p)
		}
	}
	// The tenant page's live count still counts every object.
	if body := get(t, h, "/ui/tenants/tn_1").Body.String(); !strings.Contains(body, "<dt>killed</dt>") {
		t.Errorf("tenant counts lost the killed object")
	}

	// Objects page: live statuses only by default, asked of /v1.
	body := get(t, h, "/ui/objects?tenant=tn_1").Body.String()
	if !strings.Contains(api.last(), "state=pending&state=minted&state=assigned&state=ready") {
		t.Errorf("default objects query: %s", api.last())
	}
	if !strings.Contains(body, "live-host") || strings.Contains(body, "killed-host") || !strings.Contains(body, `href="/ui/objects?all=1&amp;tenant=tn_1"`) {
		t.Errorf("objects page default: %s", body)
	}
	body = get(t, h, "/ui/objects?tenant=tn_1&all=1").Body.String()
	if strings.Contains(api.last(), "state=") || !strings.Contains(body, "live-host") || !strings.Contains(body, "killed-host") ||
		!strings.Contains(body, "Hide stopped and killed") || !strings.Contains(body, `name="all" value="1"`) {
		t.Errorf("objects page all=1 (%s): %s", api.last(), body)
	}
	// An explicit status wins, so status=killed lists the killed object.
	body = get(t, h, "/ui/objects?status=killed").Body.String()
	if !strings.HasSuffix(api.last(), "state=killed") || !strings.Contains(body, "killed-host") || strings.Contains(body, "live-host") {
		t.Errorf("objects page status=killed (%s): %s", api.last(), body)
	}
}

// TestHideKeepsAllInLinks: the pager keeps ?all=1, so does the live
// refresh (app.js re-fetches location.href, and the toggle sits inside the
// data-live region it refreshes).
func TestHideKeepsAllInLinks(t *testing.T) {
	api := populatedAPI()
	now := time.Now().UnixMilli()
	var objs []any
	for i := range 60 {
		objs = append(objs, map[string]any{"objectID": "o" + string(rune('A'+i%26)) + string(rune('a'+i/26)), "tenantID": "tn_1", "workload": "w", "status": "killed", "createdAt": now - int64(i)})
	}
	api.routes["GET /v1/objects"] = pageOf(objs...)
	h := serve(t, api)
	body := get(t, h, "/ui/objects?all=1").Body.String()
	if !strings.Contains(body, `href="/ui/objects?all=1&amp;page=2"`) {
		t.Errorf("pager drops all=1: %s", body)
	}
	for _, p := range []string{"/ui/", "/ui/tenants/tn_1", "/ui/objects"} {
		body := get(t, h, p).Body.String()
		i := strings.Index(body, `data-live="objects"`)
		if i < 0 || !strings.Contains(strings.SplitN(body[i:], "</section>", 2)[0], "Show stopped and killed") {
			t.Errorf("%s: the toggle is not inside the live objects region", p)
		}
	}
}

func TestHiddenSummary(t *testing.T) {
	if got := hiddenSummary(map[string]int{"killed": 3, "failed": 1}); got != "1 failed, 3 killed hidden" {
		t.Errorf("summary: %q", got)
	}
	if got := hiddenSummary(nil); got != "" {
		t.Errorf("empty summary: %q", got)
	}
}
