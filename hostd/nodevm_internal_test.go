package hostd

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/sandbox"
)

// A Node guest's environment points the app at the gateway's egress port
// (the only one it can reach), listens where the gateway dials it, and
// keeps the platform's variables over node.env's.
func TestNodeVMEnv(t *testing.T) {
	inst := &instance{w: &workload{name: "svc"}, depID: "d1", app: &bundle.App{Node: &bundle.NodeApp{
		Env: map[string]string{"LOG_LEVEL": "debug", "PORT": "1", "HTTP_PROXY": "http://evil"}}}}
	env := map[string]string{}
	for _, kv := range nodeVMEnv(inst, []byte("k"), "tok") {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	proxy := "http://tw:tok@192.168.72.1:3131"
	for k, want := range map[string]string{
		"HTTP_PROXY": proxy, "HTTPS_PROXY": proxy, "TW_EGRESS_PROXY": proxy, "NODE_USE_ENV_PROXY": "1",
		"PORT": "8080", "HOST": "0.0.0.0", "TW_DATA_DIR": proto.DODir, "TW_WORKLOAD": "svc", "TW_DEPLOYMENT": "d1",
		"TW_CALLER_KEY": "aw", "LOG_LEVEL": "debug", "NO_PROXY": "127.0.0.1:8080,localhost:8080,192.168.72.1:3131",
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
}

// Every boot gets a fresh caller key and proxy credential, and hostd's
// ingress and egress use the newest.
func TestNodeVMBootSpecFreshSecrets(t *testing.T) {
	np := &nodeProc{}
	inst := &instance{w: &workload{name: "svc"}, app: &bundle.App{Node: &bundle.NodeApp{}}, node: np,
		spec: sandbox.Spec{Node: &proto.NodeConfig{Argv: []string{"main.mjs"}, HeapPercent: 60}}}
	s1 := inst.bootSpec()
	k1, t1 := np.secrets()
	s2 := inst.bootSpec()
	k2, t2 := np.secrets()
	if len(k1) != 32 || t1 == "" || slices.Equal(k1, k2) || t1 == t2 || np.starts != 2 {
		t.Fatalf("secrets not fresh per boot: %x %q / %x %q (starts %d)", k1, t1, k2, t2, np.starts)
	}
	if slices.Equal(s1.Node.Env, s2.Node.Env) || inst.spec.Node.Env != nil {
		t.Fatal("bootSpec must build a new env per boot and leave inst.spec alone")
	}
	if !slices.Contains(s2.Node.Env, "TW_EGRESS_PROXY=http://tw:"+t2+"@192.168.72.1:3131") {
		t.Fatalf("env carries a stale credential: %q", s2.Node.Env)
	}
}

func TestNodeEgressState(t *testing.T) {
	if got := nodeEgressState(bundle.TierMicroVM, ""); got != EgressEnforced {
		t.Fatalf("microvm: %s", got)
	}
	if got := nodeEgressState(bundle.TierProcess, SandboxNone); got != EgressUnenforced {
		t.Fatalf("process, no sandbox: %s", got)
	}
	if got := (&nodeProc{}).proxyAddr(); got != "192.168.72.1:3131" {
		t.Fatalf("guest proxy addr %s", got)
	}
}
