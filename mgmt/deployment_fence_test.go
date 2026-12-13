package mgmt

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDeploymentViewFence (issue #909): the deployment view, so every
// GET /v1/deployments item, says whether the host fences the workload
// (Deployment.Fence), the way its assignment does: true with a Durable
// Object class, false without one or when every class is "fence": "never".
// tw upgrade counts the true ones before it restarts mgmt.
func TestDeploymentViewFence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := OpenStore(ctx, filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Frozen clock: h1 never heartbeats (as in TestMM_F9_AssignmentFence).
	st.SetClock(&stepClock{now: time.Unix(1_800_000_000, 0)})
	cust, _ := OpenFileCustody(filepath.Join(dir, "c"))
	m, err := New(Config{Store: st, Custody: cust, Broker: &Broker{}, IDSecret: []byte("0123456789abcdef"), ReapInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	kf := filepath.Join(dir, "api.env")
	writeTestOAuthFile(t, kf)
	tn, _ := m.CreateTenant(ctx, TenantRequest{Tailnet: "t.ts.net", MintMode: MintOAuth, OAuthClientFile: kf})
	m.RegisterHost(ctx, RegisterRequest{HostID: "h1", CapacityNodes: 10, Tiers: []string{"process"}}, "", "")
	for _, tc := range []struct {
		workload, jsonc string
		fence           bool
	}{
		{"web", `{"tailnet":{"tags":["tag:w"]}}`, false},
		{"agents", `{"tailnet":{"objects":{"A":{"tags":["tag:a"]}}}}`, true},
		{"cache", `{"tailnet":{"objects":{"C":{"tags":["tag:c"],"fence":"never"}}}}`, false},
	} {
		resp, err := m.Deploy(ctx, DeployRequest{TenantID: tn.ID, Workload: tc.workload,
			Bundle: makeBundle(t, map[string]string{"tailworks.jsonc": tc.jsonc, "dist/index.js": "export default {}"})})
		if err != nil {
			t.Fatal(err)
		}
		v, err := m.GetDeployment(ctx, resp.DeploymentID)
		if err != nil {
			t.Fatal(err)
		}
		if v.Fence != tc.fence {
			t.Errorf("%s: view fence = %v, want %v", tc.workload, v.Fence, tc.fence)
		}
		b, _ := json.Marshal(v)
		if want := `"fence":` + map[bool]string{true: "true", false: "false"}[tc.fence]; !strings.Contains(string(b), want) {
			t.Errorf("%s: view JSON lacks %s: %s", tc.workload, want, b)
		}
	}
}
