package hostd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/pyodide"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

const pyWorkflowEntry = `from inspect import isawaitable
from urllib.parse import urlparse, parse_qs

from js import Object
from pyodide.ffi import to_js

from workers import Response, WorkerEntrypoint, WorkflowEntrypoint


def js(v):
    return to_js(v, dict_converter=Object.fromEntries)


async def settle(v):
    while isawaitable(v):
        v = await v
    return v


class Flow(WorkflowEntrypoint):
    async def run(self, event, step):
        params = event["payload"] or {}

        @step.do("first")
        async def first():
            return params.get("amount", 0) * 2

        n = await first()
        ev = (await step.wait_for_event("wait", params["wait"], timeout="1 hour")).to_py()
        return js({"n": n, "payload": ev["payload"]})


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        u = urlparse(request.url)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        try:
            if u.path == "/create":
                i = await self.env.FLOW.create(js({"id": q["id"], "params": {"amount": 21, "wait": q["wait"]}}))
                return Response.json({"id": i.id})
            if u.path == "/status":
                st = await settle((await self.env.FLOW.get(q["id"])).status())
                return Response.json(st.to_py())
            if u.path == "/send":
                i = await self.env.FLOW.get(q["id"])
                await settle(i.send_event(js({"type": q["type"], "payload": {"from": "app"}})))
                return Response.json({"sent": True})
        except Exception as e:
            return Response.json({"error": str(e)})
        return Response.json({"error": "no route"})
`

// TestPythonWorkflowSurvivesRestart (issue #424): a Python Workflow on a
// host. Its approval wait is listed (the JavaScript runtime reported it),
// app code can't approve it, and both it and an instance waiting for an
// ordinary event still wait after a hostd restart. Then the event resumes
// one and a tailnet identity holding the approve grant decides the other,
// which sees that identity.
func TestPythonWorkflowSurvivesRestart(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("short")
	}
	pd, err := pyodide.UserDir()
	if err != nil {
		t.Skip(err)
	}
	if err := pyodide.Ensure(context.Background(), pd, ""); err != nil {
		t.Skipf("no Pyodide bundles (offline?): %v", err)
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	e := hostdtest.Start(t, hostdtest.Options{Fake: fakemgmt.Config{StaticKey: nettest.DummyKey}, PyodideDir: pd,
		Tenant: mgmtapi.Tenant{Tailnet: "a.ts.net", ControlURL: ctl.URL, MintMode: "static"}})
	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pywf", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers"],
  "workflows": [{"name": "refund", "binding": "FLOW", "class_name": "Flow"}]}`),
		"tw-bundle.json": []byte(`{"main": "src/entry.py"}`),
		"src/entry.py":   []byte(pyWorkflowEntry),
	}
	dep := e.DeployFiles(files, "pywf")
	wl := e.WaitActive("pywf", dep, 90*time.Second)
	client, err := nettest.NewNode(context.Background(), ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(e.Dir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	waitPeerOf(t, client, wl.IP)
	hc := client.HTTPClient(60 * time.Second)
	base := "http://" + wl.IP
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, bytes.NewReader([]byte(body)))
		if body != "" {
			req.Header.Set("content-type", "application/json")
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var r map[string]any
		json.Unmarshal(b, &r)
		return resp.StatusCode, r
	}
	waitStatus := func(id, want string) map[string]any {
		t.Helper()
		var r map[string]any
		deadline := time.Now().Add(60 * time.Second)
		for {
			_, r = call("GET", "/status?id="+id, "")
			if r["status"] == want {
				return r
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v, want %s", id, r, want)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	pending := func() []hostd.Approval {
		var out []hostd.Approval
		for _, a := range e.Host.ListApprovals(e.TenantID, true) {
			if a.Workload == "pywf" && a.Workflow == "refund" {
				out = append(out, a)
			}
		}
		return out
	}

	for _, c := range []struct{ id, wait string }{{"a1", "approval"}, {"e1", "note"}} {
		if code, r := call("GET", "/create?id="+c.id+"&wait="+c.wait, ""); code != 200 || r["id"] != c.id {
			t.Fatalf("create %s: %d %v", c.id, code, r)
		}
		waitStatus(c.id, "waiting")
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		p := pending()
		if len(p) == 1 && p[0].Instance == "a1" && p[0].Step == "wait" && p[0].Facts["amount"] == 21 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending approvals %+v, want a1's", p)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if _, r := call("GET", "/send?type=approval&id=a1", ""); !strings.Contains(fmtJSON(r), "approval_requires_identity") {
		t.Fatalf("app-sent approval: %v", r)
	}

	e.Restart()
	wl = e.WaitActive("pywf", dep, 90*time.Second)
	waitPeerOf(t, client, wl.IP)
	base = "http://" + wl.IP
	waitStatus("a1", "waiting")
	waitStatus("e1", "waiting")
	if p := pending(); len(p) != 1 || p[0].Instance != "a1" {
		t.Fatalf("pending approvals after the restart: %+v", p)
	}

	if _, r := call("GET", "/send?type=note&id=e1", ""); r["sent"] != true {
		t.Fatalf("send: %v", r)
	}
	if r := waitStatus("e1", "complete"); fmtJSON(r["output"]) != `{"n":42,"payload":{"from":"app"}}` {
		t.Fatalf("e1: %v", r)
	}

	ctl.Server.SetGlobalAppCaps(tailcfg.PeerCapMap{hostd.ApproveCap: []tailcfg.RawMessage{`{"workflows":["refund"]}`}})
	deadline = time.Now().Add(30 * time.Second)
	for {
		code, r := call("POST", "/_tw/approvals/refund/a1", `{"decision":"approve","approver":{"user":"forged"}}`)
		if code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("approve: %d %v", code, r)
		}
		time.Sleep(500 * time.Millisecond)
	}
	r := waitStatus("a1", "complete")
	if out := fmtJSON(r["output"]); !strings.Contains(out, `"node":"ttest-client.`) || !strings.Contains(out, `"via":"tailnet"`) || strings.Contains(out, "forged") {
		t.Fatalf("a1 saw %s", out)
	}
}

func fmtJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
