//go:build e2eplacement

package placement

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/cliflow"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// joinFakeAPI is the Tailscale API the mgmt machine's tw up and mgmt use
// (the fake OAuth client, single-use keys testcontrol accepts, device
// deletes). The policy can't be read (403): tw up and tw deploy then rely
// on the mints, as with an OAuth client without policy_file:read.
func joinFakeAPI(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		p := r.URL.Path
		if p == "/api/v2/oauth/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": fakeToken, "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != fakeToken {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "POST" && strings.HasSuffix(p, "/keys"):
			n++
			json.NewEncoder(w).Encode(map[string]string{"id": fmt.Sprintf("k%d", n), "key": nettest.DummyKey})
		case strings.Contains(p, "/keys/") && r.Method == "GET":
			json.NewEncoder(w).Encode(map[string]any{"id": p[strings.LastIndex(p, "/")+1:], "invalid": true})
		case r.Method == "DELETE":
			w.WriteHeader(200)
		case r.Method == "GET" && strings.HasPrefix(p, "/api/v2/device/"):
			id := strings.TrimPrefix(p, "/api/v2/device/")
			json.NewEncoder(w).Encode(map[string]string{"id": id, "nodeId": id})
		default:
			w.WriteHeader(403) // the policy and the device list: not readable
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestUpJoinHermetic (#744): `tw up --join <file>` on a second state dir,
// with the join file `tw host add` wrote on the mgmt machine (a tw up of
// its own), brings the host live: mgmt lists it live and places a deploy
// pinned to it. tw status and tw doctor there report a joined host, and
// after tw down a plain tw up brings the same host back with no flags.
func TestUpJoinHermetic(t *testing.T) {
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	if !hostdtest.HasNode() {
		t.Skip("node not available (needed to bundle the app)")
	}
	root, err := hostdtest.ShortDir("tw-jn-")
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	api := joinFakeAPI(t)
	bin := cliflow.BuildBinaries(t)
	mgmtDir, hostDir := filepath.Join(root, "a"), filepath.Join(root, "b")
	env := append(os.Environ(), "TW_WORKERD="+wd, "TW_NO_UPDATE_CHECK=1")
	run := func(state string, args ...string) (string, string, error) {
		cmd := exec.Command(filepath.Join(bin, "tw"), append([]string{"--state-dir", state}, args...)...)
		cmd.Dir, cmd.Env = root, env
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		err := cmd.Run()
		return so.String(), netd.Redact(se.String()), err
	}
	must := func(state string, out any, args ...string) string {
		t.Helper()
		so, se, err := run(state, args...)
		if err != nil {
			t.Fatalf("tw %s (%s): %v\n%s\n%s", strings.Join(args, " "), filepath.Base(state), err, so, se)
		}
		if out != nil {
			if err := json.Unmarshal([]byte(so), out); err != nil {
				t.Fatalf("tw %s: bad JSON: %v\n%s", strings.Join(args, " "), err, so)
			}
		}
		return so
	}
	t.Cleanup(func() {
		if t.Failed() {
			for _, st := range []string{mgmtDir, hostDir} {
				for _, c := range []string{"supervisor", "mgmt", "hostd"} {
					b, _ := os.ReadFile(filepath.Join(st, "logs", c+".log"))
					t.Logf("---- %s %s.log (tail)\n%s", filepath.Base(st), c, netd.Redact(string(b[max(0, len(b)-5000):])))
				}
			}
		}
		run(hostDir, "down")
		run(mgmtDir, "down", "--purge")
		if !t.Failed() || os.Getenv("TW_KEEP") == "" {
			os.RemoveAll(root)
		}
	})

	// The mgmt machine: an all-in-one tw up (its own embedded host h1).
	keyFile := cliflow.WriteFakeOAuthFile(t, filepath.Join(root, "oauth.env"))
	must(mgmtDir, nil, "up", "--oauth-client-file", keyFile, "--tailnet", nettest.MagicDNSDomain, "--yes", "--control-url", ctl.URL,
		"--tsapi-url", api.URL, "--hostname-prefix", "tw-ja-", "--mgmt-hostname", "tw-jn-mgmt", "--host-id", "h1", "--json")

	// tw host add writes the join file and names tw up --join.
	joinFile := filepath.Join(root, "h2.join.env")
	out := must(mgmtDir, nil, "host", "add", "h2", "--out", joinFile)
	if !strings.Contains(out, "tw up --join h2.join.env") || strings.Contains(out, "tw-hostd") {
		t.Fatalf("tw host add's runbook:\n%s", out)
	}

	// The new machine: tw up --join (no OAuth client, no other flags but
	// this test's hostname prefix).
	var up struct {
		HostID, Mode, JoinedTo string
		Started                bool
	}
	must(hostDir, &up, "up", "--join", joinFile, "--hostname-prefix", "tw-jb-", "--json")
	if up.HostID != "h2" || up.Mode != "joined" || !strings.HasPrefix(up.JoinedTo, "http://tw-jn-mgmt.") || !up.Started {
		t.Fatalf("tw up --join: %+v", up)
	}
	if _, err := os.Stat(joinFile); !os.IsNotExist(err) {
		t.Fatalf("the join file was not consumed (stat: %v)", err)
	}
	var cfg map[string]any
	b, _ := os.ReadFile(filepath.Join(hostDir, "tw.json"))
	json.Unmarshal(b, &cfg)
	for _, k := range []string{"oauthClientFile", "oauthClientID", "apiKeyFile", "mgmtHostname", "tenantID"} {
		if _, ok := cfg[k]; ok {
			t.Errorf("the joined host's tw.json has %s: %s", k, b)
		}
	}
	if cfg["mode"] != "joined" || cfg["hostID"] != "h2" {
		t.Fatalf("tw.json: %s", b)
	}

	waitLive := func(id string) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for {
			var hosts []struct{ HostID, Status string }
			must(mgmtDir, &hosts, "host", "ls", "--json")
			for _, h := range hosts {
				if h.HostID == id && h.Status == "live" {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("host %s is not live on mgmt: %+v", id, hosts)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	waitLive("h2")

	// A deploy placed on the joined host.
	app := filepath.Join(root, "app")
	os.MkdirAll(filepath.Join(app, "src"), 0o755)
	os.WriteFile(filepath.Join(app, "wrangler.jsonc"), []byte(`{"name": "joinapp", "main": "src/index.js", "compatibility_date": "2026-04-01"}`), 0o644)
	os.WriteFile(filepath.Join(app, "src", "index.js"), []byte(`export default { async fetch() { return new Response("join ok\n"); } };`), 0o644)
	var dep struct{ Host, Status string }
	must(mgmtDir, &dep, "deploy", app, "--host", "h2", "--json")
	if dep.Host != "h2" {
		t.Fatalf("tw deploy --host h2: %+v", dep)
	}

	// tw status and tw doctor on the joined host.
	var st struct {
		Healthy, Supervisor, Host bool
		Mode, JoinedTo            string
		Workloads                 []struct{ Workload, Status string }
	}
	must(hostDir, &st, "status", "--json")
	if !st.Healthy || !st.Host || st.Mode != "joined" || st.JoinedTo != up.JoinedTo {
		t.Fatalf("tw status on the joined host: %+v", st)
	}
	found := false
	for _, w := range st.Workloads {
		found = found || w.Workload == "joinapp"
	}
	if !found {
		t.Fatalf("tw status on the joined host doesn't list joinapp: %+v", st.Workloads)
	}
	so, _, _ := run(hostDir, "doctor", "--json")
	var doc struct {
		Checks []struct{ Name, Status, Detail string }
	}
	json.Unmarshal([]byte(so), &doc)
	rows := map[string]string{}
	for _, c := range doc.Checks {
		rows[c.Name] = c.Status + " " + c.Detail
	}
	if !strings.HasPrefix(rows["transport"], "ok ") || !strings.Contains(rows["transport"], "joined to mgmt") || !strings.HasPrefix(rows["mint_mode"], "info ") {
		t.Fatalf("tw doctor on the joined host: transport %q, mint_mode %q", rows["transport"], rows["mint_mode"])
	}
	if lg := must(hostDir, nil, "logs", "--component", "hostd"); !strings.Contains(lg, "h2") {
		t.Fatalf("tw logs --component hostd on the joined host:\n%s", lg)
	}

	// tw down, then a plain tw up: the same host comes back.
	must(hostDir, nil, "down")
	var again struct{ HostID, Mode string }
	must(hostDir, &again, "up", "--json")
	if again.HostID != "h2" || again.Mode != "joined" {
		t.Fatalf("plain tw up on the joined host: %+v", again)
	}
	waitLive("h2")
	must(hostDir, &st, "status", "--json")
	if !st.Healthy {
		t.Fatalf("tw status after the restart: %+v", st)
	}
	t.Logf("tw status on the joined host:\n%s", must(hostDir, nil, "status"))
}
