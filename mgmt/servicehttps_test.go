package mgmt

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// TestServiceHTTPSDeploy (#749): a workload with tailnet.service and
// tailnet.https gets a Service definition with tcp:80 and tcp:443; a
// redeploy without https goes back to tcp:80 only; ports an admin added
// stay.
func TestServiceHTTPSDeploy(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.ts.policy = svcPolicy
	tn := v1Tenant(t, e, "ttest.ts.net", nil)
	c := e.c
	// h1 predates #749: placement must not pick it for svc+https.
	v1Host(t, e, "h1")
	eb := c.fail("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "web", "bundle": svcBundle(t, `, "service": true, "https": true`)}, 409, "feature_unavailable")
	if !strings.Contains(eb["message"].(string), features.ServiceHTTPS) {
		t.Fatalf("refusal %v, want it to name %s", eb["message"], features.ServiceHTTPS)
	}
	e.asHost("h2").ok("PUT", "/v1/hosts/h2", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}, "features": []string{features.ServiceHTTPS}}, nil)
	ports := func() []string {
		var out []string
		switch p := e.ts.services["svc:web"]["ports"].(type) {
		case []any:
			for _, x := range p {
				out = append(out, x.(string))
			}
		case []string:
			out = p
		}
		slices.Sort(out)
		return out
	}
	deploy := func(extra string) {
		c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "web", "bundle": svcBundle(t, `, "service": true`+extra)}, nil)
	}

	deploy(`, "https": true`)
	if p := ports(); !slices.Equal(p, []string{"tcp:443", "tcp:80"}) {
		t.Fatalf("with https: ports %v, want tcp:80 and tcp:443", p)
	}
	puts := e.ts.svcPuts
	deploy(`, "https": true`)
	if e.ts.svcPuts != puts {
		t.Fatal("a redeploy with the same ports rewrote the Service")
	}
	deploy(``)
	if p := ports(); !slices.Equal(p, []string{"tcp:80"}) {
		t.Fatalf("https turned off: ports %v, want tcp:80 only", p)
	}
	// An admin's own port survives both ways.
	e.ts.services["svc:web"]["ports"] = []any{"tcp:80", "tcp:8443"}
	deploy(`, "https": true`)
	if p := ports(); !slices.Equal(p, []string{"tcp:443", "tcp:80", "tcp:8443"}) {
		t.Fatalf("https on with an admin port: %v", p)
	}
	deploy(``)
	if p := ports(); !slices.Equal(p, []string{"tcp:80", "tcp:8443"}) {
		t.Fatalf("https off with an admin port: %v", p)
	}
}

// TestServiceHTTPSPreflight: with https on, the preflight warns about a
// caller granted the Service's :80 but not its :443, and the caps lint's
// suggested grant covers both ports.
func TestServiceHTTPSPreflight(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.ts.policy = svcPolicy // tag:ttest → svc:web on tcp:80 only
	tn := v1Tenant(t, e, "ttest.ts.net", nil)
	v1Host(t, e, "h1")
	var pf PreflightResult
	e.c.ok("POST", "/v1/deployments?dryRun=true", map[string]any{"tenantID": tn, "workload": "web", "bundle": svcBundle(t, `, "service": true, "https": true`)}, &pf)
	found := false
	for _, w := range pf.AccessWarnings {
		if strings.Contains(w, "tag:ttest") && strings.Contains(w, "tcp:443") && strings.Contains(w, "svc:web") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no :443 warning for tag:ttest in %q", pf.AccessWarnings)
	}
	var off PreflightResult
	e.c.ok("POST", "/v1/deployments?dryRun=true", map[string]any{"tenantID": tn, "workload": "web", "bundle": svcBundle(t, `, "service": true`)}, &off)
	for _, w := range off.AccessWarnings {
		if strings.Contains(w, "tcp:443") {
			t.Fatalf("a :443 warning without https: %q", w)
		}
	}
}

func TestServiceHTTPSWarnings(t *testing.T) {
	t.Parallel()
	pol, err := ParsePolicy([]byte(`{"grants": [
		{"src": ["tag:a"], "dst": ["svc:web"], "ip": ["tcp:80"]},
		{"src": ["tag:b"], "dst": ["svc:web"], "ip": ["tcp:80", "tcp:443"]},
		{"src": ["tag:c"], "dst": ["svc:web"], "ip": ["*"]},
		{"src": ["tag:d"], "dst": ["svc:web"], "ip": ["tcp:80"]},
		{"src": ["tag:d"], "dst": ["svc:web"], "ip": ["tcp:400-500"]},
		{"src": ["tag:e"], "dst": ["svc:other"], "ip": ["tcp:80"]},
		{"src": ["tag:a"], "dst": ["tag:tw-wl-web"], "ip": ["tcp:80"], "app": {"example.com/cap/x": [{}]}},
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	w := serviceHTTPSWarnings(pol, "svc:web", true)
	if len(w) != 1 || !strings.Contains(w[0], "tag:a") || !strings.Contains(w[0], `"ip": ["tcp:443"]`) {
		t.Fatalf("warnings %q, want one for tag:a with the tcp:443 grant", w)
	}
	if w := serviceHTTPSWarnings(pol, "svc:web", false); w != nil {
		t.Fatalf("without https: %q", w)
	}
	// The caps lint suggests a grant on both ports with https.
	cw := serviceCapWarnings(pol, "svc:web", []string{"tag:tw-wl-web"}, true)
	if len(cw) != 1 || !strings.Contains(cw[0], `"ip":["tcp:80","tcp:443"]`) {
		t.Fatalf("caps lint with https: %q", cw)
	}
}

func TestServiceDefPorts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		have  []string
		https bool
		want  []string
	}{
		{nil, false, []string{"tcp:80"}},
		{nil, true, []string{"tcp:80", "tcp:443"}},
		{[]string{"tcp:80", "tcp:443"}, false, []string{"tcp:80"}},
		{[]string{"tcp:9000"}, true, []string{"tcp:80", "tcp:443", "tcp:9000"}},
	} {
		if got := serviceDefPorts(c.have, c.https); !slices.Equal(got, c.want) {
			t.Errorf("serviceDefPorts(%v, %v) = %v, want %v", c.have, c.https, got, c.want)
		}
	}
	if !sameServicePorts([]string{"tcp:443", "tcp:80"}, []string{"tcp:80", "tcp:443"}) || sameServicePorts([]string{"tcp:80"}, []string{"tcp:80", "tcp:443"}) {
		t.Fatal("sameServicePorts")
	}
}
