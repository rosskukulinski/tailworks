package mgmt

import (
	"encoding/base64"
	"strings"
	"testing"
)

// The Service default (#750): tailnet.service absent with replicas > 1 means
// svc:<workload>; explicit false opts out; true or a name work as before;
// Headscale skips the default without an error.
func TestServiceDefaultResolution(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		replicas int
		service  string // raw tailnet.service; "" for absent
		want     string
		def      bool
	}{
		{"AbsentOneReplica", 1, "", "", false},
		{"AbsentNoReplicas", 0, "", "", false},
		{"AbsentThreeReplicas", 3, "", "svc:web", true},
		{"NullThreeReplicas", 3, "null", "svc:web", true},
		{"FalseThreeReplicas", 3, "false", "", false},
		{"TrueOneReplica", 1, "true", "svc:web", false},
		{"NameThreeReplicas", 3, `"shop"`, "svc:shop", false},
		{"FullNameOneReplica", 1, `"svc:shop"`, "svc:shop", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &TwConfig{Replicas: tc.replicas}
			if tc.service != "" {
				cfg.Tailnet.Service = []byte(tc.service)
			}
			got, err := cfg.ServiceName("web")
			if err != nil || got != tc.want {
				t.Fatalf("ServiceName = %q, %v; want %q", got, err, tc.want)
			}
			if d := cfg.ServiceDefaulted(); d != tc.def {
				t.Fatalf("ServiceDefaulted = %v, want %v", d, tc.def)
			}
		})
	}
	var nilCfg *TwConfig
	if nilCfg.ServiceDefaulted() {
		t.Fatal("nil config defaulted")
	}

	wl := func() []ClassConfig { return []ClassConfig{{Class: WorkloadNamespace, Tags: []string{"tag:tw-web"}}} }
	three := &TwConfig{Replicas: 3}
	t.Run("Headscale", func(t *testing.T) {
		hs := Tenant{MintMode: MintHeadscale}
		classes := wl()
		if name, err := applyTeamService(hs, three, "web", classes); err != nil || name != "" || classes[0].Service != "" {
			t.Fatalf("Headscale default: %q %v %+v", name, err, classes)
		}
		// An explicit Service still resolves; the deploy refuses it
		// (profile_unsupported, headscale.go).
		explicit := &TwConfig{Replicas: 3}
		explicit.Tailnet.Service = []byte("true")
		if name, _ := applyTeamService(hs, explicit, "web", wl()); name != "svc:web" {
			t.Fatalf("Headscale explicit: %q", name)
		}
	})
	t.Run("TeamPrefix", func(t *testing.T) {
		if name, err := applyTeamService(Tenant{NamePrefix: "b"}, three, "web", wl()); err != nil || name != "svc:b-web" {
			t.Fatalf("prefixed default: %q %v", name, err)
		}
	})
	t.Run("NoWorkloadNode", func(t *testing.T) {
		// No tailnet.tags: no default (checkReplicas says replicas needs
		// tags), not tailnet.service's error.
		if name, err := applyService(three, "web", nil); err != nil || name != "" {
			t.Fatalf("no workload node: %q %v", name, err)
		}
	})
}

// A replicas: 2 workload with no tailnet.service creates svc:<workload> and
// every replica's assignment carries it (what the host advertises,
// hostd/service.go); a missing Services scope fails with the opt-out.
func TestServiceDefaultDeploy(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.ts.policy = svcPolicy
	tn := v1Tenant(t, e, "ttest.ts.net", nil)
	hosts := map[string]*apiClient{}
	for _, id := range []string{"h1", "h2"} {
		hosts[id] = v1Host(t, e, id)
	}
	c := e.c
	bundle := func(jsonc string) string {
		return base64.StdEncoding.EncodeToString(makeBundle(t, map[string]string{"tailworks.jsonc": jsonc, "dist/index.js": "export default {}"}))
	}

	var pf PreflightResult
	c.ok("POST", "/v1/deployments?dryRun=true", map[string]any{"tenantID": tn, "workload": "web", "bundle": bundle(`{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"] } }`)}, &pf)
	if !pf.OK || pf.Service != "svc:web" {
		t.Fatalf("preflight %+v", pf)
	}
	var dep DeploymentView
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "web", "bundle": bundle(`{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"] } }`)}, &dep)
	if sv := e.ts.services["svc:web"]; sv == nil || sv["comment"] != serviceOwner(tn, "web") {
		t.Fatalf("service definition %v", sv)
	}
	if dep.Endpoint.Service == nil || dep.Endpoint.Service.Name != "svc:web" {
		t.Fatalf("endpoint.service %+v", dep.Endpoint.Service)
	}
	got := map[string]string{}
	for id, h := range hosts {
		var as []Assignment
		replicasClientFor(t, h).items("/v1/hosts/"+id+"/assignments", &as)
		for _, a := range as {
			got[a.Workload] = a.Service
		}
	}
	if got["web"] != "svc:web" || got["web--r2"] != "svc:web" {
		t.Fatalf("assignments' Service %v", got)
	}

	// "service": false: the replicas deploy without one.
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "plain", "bundle": bundle(`{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"], "service": false } }`)}, nil)
	if _, ok := e.ts.services["svc:plain"]; ok {
		t.Fatal(`"service": false created a Service`)
	}

	// No Services scope: the defaulted Service fails with the opt-out.
	e.ts.svcDenied = true
	eb := c.fail("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "denied", "bundle": bundle(`{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"] } }`)}, 502, "service_api_failed")
	if msg, _ := eb["message"].(string); !strings.Contains(msg, "Services") || !strings.Contains(msg, `"service": false`) {
		t.Fatalf("message %v", eb["message"])
	}
	eb = c.fail("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "denied", "bundle": bundle(`{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"], "service": true } }`)}, 502, "service_api_failed")
	if msg, _ := eb["message"].(string); strings.Contains(msg, `"service": false`) {
		t.Fatalf("explicit Service got the default's opt-out: %v", msg)
	}
}
