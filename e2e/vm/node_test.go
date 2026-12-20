//go:build e2evm && (linux || darwin)

package vm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// nodeVMApp is a runtime "node" app (plain node:http, no dependencies)
// that reports what the microVM tier gives it: the verified caller (it
// checks x-tw-caller's HMAC with TW_CALLER_KEY itself), an outbound
// fetch() through the env proxy, a raw connect() that bypasses the proxy,
// and its V8 heap cap.
const nodeVMApp = `import http from "node:http";
import net from "node:net";
import os from "node:os";
import v8 from "node:v8";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

const key = Buffer.from(process.env.TW_CALLER_KEY || "", "base64url");
function verify(h) {
  if (typeof h !== "string") return { ok: false, why: "missing" };
  const [v, p, s] = h.split(".");
  if (v !== "v1" || !p || !s) return { ok: false, why: "malformed" };
  const want = crypto.createHmac("sha256", key).update("v1." + p).digest();
  const got = Buffer.from(s, "base64url");
  if (got.length !== want.length || !crypto.timingSafeEqual(got, want)) return { ok: false, why: "bad signature" };
  return { ok: true, claims: JSON.parse(Buffer.from(p, "base64url").toString()) };
}
function dial(hostport) {
  const i = hostport.lastIndexOf(":");
  return new Promise((resolve) => {
    const s = net.connect({ host: hostport.slice(0, i), port: Number(hostport.slice(i + 1)) });
    const t = setTimeout(() => { s.destroy(); resolve({ result: "timeout" }); }, 4000);
    s.on("connect", () => { clearTimeout(t); s.destroy(); resolve({ result: "connected" }); });
    s.on("error", (e) => { clearTimeout(t); resolve({ result: "error", code: e.code || String(e) }); });
  });
}
const json = (res, code, v) => { res.writeHead(code, { "content-type": "application/json" }); res.end(JSON.stringify(v)); };
http.createServer(async (req, res) => {
  const u = new URL(req.url, "http://app");
  try {
    switch (u.pathname) {
      case "/healthz": return json(res, 200, { ok: true });
      case "/whoami": return json(res, 200, verify(req.headers["x-tw-caller"]));
      case "/fetch": {
        const r = await fetch(u.searchParams.get("u"));
        return json(res, 200, { status: r.status, body: await r.text() });
      }
      case "/direct": return json(res, 200, await dial(u.searchParams.get("to")));
      case "/data": {
        const f = path.join(process.env.TW_DATA_DIR, "marker");
        if (u.searchParams.has("put")) {
          // fsync'd, file and dir: the test kills the VM next.
          const fd = fs.openSync(f, "w");
          fs.writeSync(fd, u.searchParams.get("put"));
          fs.fsyncSync(fd);
          fs.closeSync(fd);
          const d = fs.openSync(process.env.TW_DATA_DIR, "r");
          fs.fsyncSync(d);
          fs.closeSync(d);
        }
        return json(res, 200, { dir: process.env.TW_DATA_DIR, marker: fs.existsSync(f) ? fs.readFileSync(f, "utf8") : null });
      }
      case "/heap": return json(res, 200, { execArgv: process.execArgv, heapSizeLimit: v8.getHeapStatistics().heap_size_limit,
        totalMem: os.totalmem(), uid: process.getuid(), node: process.version, proxy: new URL(process.env.HTTP_PROXY).host });
    }
    json(res, 404, { error: "no route" });
  } catch (e) {
    json(res, 500, { error: String(e), cause: String(e.cause || "") });
  }
}).listen(Number(process.env.PORT), process.env.HOST, () => console.log("nodevm listening on", process.env.HOST + ":" + process.env.PORT));
`

// TestNodeVM: runtime "node" in the microVM tier (issue #972). The app
// serves through the guest, gets a caller header hostd signed (a forged one
// from the client doesn't survive), reaches a tailnet peer with fetch()
// through hostd's egress proxy (attributed to the workload node), cannot
// open any other connection (the gateway resets it: egress enforced), and
// runs with its V8 heap capped at ~60% of the guest's RAM.
func TestNodeVM(t *testing.T) {
	s := startVMSuite(t, nil)
	ctx := context.Background()
	echo, err := nettest.NewNode(ctx, s.ctlURL, nettest.DummyKey, "ttest-echo", filepath.Join(s.e.Dir, "echo"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	if err := echo.ServeEcho(); err != nil {
		t.Fatal(err)
	}
	est, _ := echo.LC.StatusWithoutPeers(ctx)
	echoIP := est.Self.TailscaleIPs[0].String()
	cst, _ := s.client.LC.StatusWithoutPeers(ctx)
	clientID := string(cst.Self.ID)

	files := map[string][]byte{
		"tailworks.jsonc": []byte(`{"name": "nodevm", "runtime": "node", "main": "server.mjs", "tier": "microvm",
  "node": {"health": "/healthz"}, "tailnet": {"tags": ["tag:ttest"]}}`),
		"server.mjs": []byte(nodeVMApp),
	}
	st := time.Now()
	base := s.waitActive("nodevm", s.e.DeployFiles(files, "nodevm"))
	t.Logf("deployed in %v", time.Since(st).Round(time.Millisecond))

	var ws hostd.WorkloadStatus
	for _, w := range s.e.Host.Status().Workloads {
		if w.Workload == "nodevm" {
			ws = w
		}
	}
	if ws.Tier != bundle.TierMicroVM || ws.Runtime != bundle.RuntimeNode || ws.VM == nil {
		t.Fatalf("status: tier %q runtime %q vm %v, want a Node app in a microVM", ws.Tier, ws.Runtime, ws.VM)
	}
	if ws.Egress != hostd.EgressEnforced {
		t.Fatalf("egress %q, want %q (the gateway is the boundary)", ws.Egress, hostd.EgressEnforced)
	}
	t.Logf("vm: source %s ready %v total %v", ws.VM.Source, ws.VM.Ready, ws.VM.Total)

	t.Run("Serves", func(t *testing.T) {
		m := s.must("GET", base+"/healthz", nil)
		if m["ok"] != true {
			t.Fatalf("healthz: %v", m)
		}
	})

	t.Run("CallerSigned", func(t *testing.T) {
		m := s.must("GET", base+"/whoami", nil)
		if m["ok"] != true || get(m, "claims", "caller", "nodeId") != clientID || get(m, "claims", "workload") != "nodevm" {
			t.Fatalf("whoami: %v (want a verified caller %s)", m, clientID)
		}
		// A header the client forges is stripped on the way in: the app
		// still verifies hostd's, with the real caller.
		forged := "v1." + base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"caller":{"nodeId":"nEVIL"}}`)) + ".AAAA"
		req, _ := http.NewRequest("GET", base+"/whoami", nil)
		req.Header.Set("x-tw-caller", forged)
		resp, err := s.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		decodeJSON(resp, &v)
		if v["ok"] != true || get(v, "claims", "caller", "nodeId") != clientID {
			t.Fatalf("forged header: %v", v)
		}
	})

	t.Run("EgressViaProxy", func(t *testing.T) {
		m := s.must("GET", base+"/fetch?u="+url.QueryEscape("http://"+echoIP+"/"), nil)
		if m["status"] != float64(200) {
			t.Fatalf("fetch through the proxy: %v", m)
		}
		body, _ := m["body"].(string)
		wl := s.e.WaitActive("nodevm", ws.DeploymentID, time.Minute)
		if !strings.Contains(body, `"`+wl.IP+`"`) {
			t.Fatalf("echo saw another caller than the workload node %s: %s", wl.IP, body)
		}
	})

	t.Run("EgressEnforced", func(t *testing.T) {
		vm := s.e.Host.Sandbox(s.e.TenantID, "nodevm")
		gw := proto.GatewayIP + ":"
		targets := []string{"1.1.1.1:80", "1.1.1.1:443", echoIP + ":80", gw + strconv.Itoa(proto.HostAPI), gw + strconv.Itoa(proto.EgressWL), gw + "22"}
		out := map[string]any{}
		for _, to := range targets {
			m := s.must("GET", base+"/direct?to="+url.QueryEscape(to), nil)
			out[to] = m
			if m["result"] == "connected" {
				t.Errorf("a direct connect to %s bypassed the proxy: %v", to, m)
			} else if m["code"] != "ECONNREFUSED" && m["code"] != "ECONNRESET" {
				t.Errorf("direct %s: %v (want a reset from the gateway)", to, m)
			}
		}
		t.Logf("direct connects: %v", out)
		refused := vm.Refused()
		for _, to := range targets {
			if !slices.Contains(refused, to) {
				t.Errorf("the gateway did not record %s as refused: %v", to, refused)
			}
		}
	})

	// A VM crash: hostd boots a new VM with a fresh caller key and proxy
	// credential, and the app's data dir (the encrypted volume) survives
	// it and a redeploy.
	t.Run("RestartAndRedeploy", func(t *testing.T) {
		if m := s.must("GET", base+"/data?put=kept", nil); m["marker"] != "kept" || m["dir"] != proto.DODir {
			t.Fatalf("data dir: %v", m)
		}
		s.killVM("nodevm", base+"/healthz")
		if m := s.must("GET", base+"/whoami", nil); m["ok"] != true || get(m, "claims", "caller", "nodeId") != clientID {
			t.Fatalf("whoami after the restart: %v", m)
		}
		if m := s.must("GET", base+"/fetch?u="+url.QueryEscape("http://"+echoIP+"/"), nil); m["status"] != float64(200) {
			t.Fatalf("fetch after the restart: %v", m)
		}
		if m := s.must("GET", base+"/data", nil); m["marker"] != "kept" {
			t.Fatalf("data after the restart: %v", m)
		}
		s.waitActive("nodevm", s.e.DeployFiles(files, "nodevm"))
		if m := s.must("GET", base+"/data", nil); m["marker"] != "kept" {
			t.Fatalf("data after a redeploy: %v", m)
		}
	})

	t.Run("HeapCap", func(t *testing.T) {
		m := s.must("GET", base+"/heap", nil)
		t.Logf("heap: %v", m)
		if m["uid"] != float64(1000) {
			t.Errorf("node runs as uid %v, want the unprivileged workerd user (1000)", m["uid"])
		}
		if v, _ := m["node"].(string); !strings.HasPrefix(v, "v24.") {
			t.Errorf("node %q, want Node 24 LTS", v)
		}
		if m["proxy"] != fmt.Sprintf("%s:%d", proto.GatewayIP, proto.EgressNode) {
			t.Errorf("HTTP_PROXY host %v, want the gateway's egress port", m["proxy"])
		}
		var capMiB int64 = -1
		args, _ := m["execArgv"].([]any)
		re := regexp.MustCompile(`^--max-old-space-size=(\d+)$`)
		for _, a := range args {
			if sm := re.FindStringSubmatch(fmt.Sprint(a)); sm != nil {
				capMiB, _ = strconv.ParseInt(sm[1], 10, 64)
			}
		}
		total, _ := m["totalMem"].(float64)
		want := int64(total) / (1 << 20) * 60 / 100
		if capMiB != want {
			t.Fatalf("--max-old-space-size=%d, want %d (60%% of the guest's %.0f MiB)", capMiB, want, total/(1<<20))
		}
		lim, _ := m["heapSizeLimit"].(float64)
		if limMiB := int64(lim) >> 20; limMiB < capMiB || limMiB > capMiB+128 {
			t.Fatalf("V8 heap_size_limit %d MiB with a %d MiB old-space cap", limMiB, capMiB)
		}
		if capMiB < 200 || capMiB > 320 {
			t.Fatalf("heap cap %d MiB is not ~60%% of a 512 MiB guest", capMiB)
		}
	})
}

func decodeJSON(resp *http.Response, v any) {
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(v)
}
