package gen_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// pyWfEntry is a Python Workflow app: steps with dependencies (the shape of
// python-workers-examples' workflows example), a retried step, a sleep, a
// long sleep_until, an event wait and an approval wait, driven from the
// Python Worker through env.FLOW.
const pyWfEntry = `from inspect import isawaitable
from datetime import datetime, timedelta, timezone
from urllib.parse import urlparse, parse_qs

from js import Object
from pyodide.ffi import to_js

from workers import Response, WorkerEntrypoint, WorkflowEntrypoint


def js(v):
    return to_js(v, dict_converter=Object.fromEntries)


async def settle(v):
    # The SDK's instance methods return the binding's promise unawaited.
    while isawaitable(v):
        v = await v
    return v


tries = 0


class Flow(WorkflowEntrypoint):
    async def run(self, event, step):
        params = event["payload"] or {}

        @step.do("first")
        async def first():
            return {"n": params.get("n", 0)}

        @step.do("second", depends=[first], concurrent=True)
        async def second(a):
            return a["n"] + 1

        @step.do("flaky", config={"retries": {"limit": 3, "delay": 10, "backoff": "constant"}})
        async def flaky():
            global tries
            tries += 1
            if tries < 2:
                raise ValueError("try again")
            return tries

        b = await second()
        await flaky()
        await step.sleep("nap", 10)
        if params.get("long"):
            await step.sleep_until("later", datetime.now(timezone.utc) + timedelta(hours=1))
            return js({"b": b, "slept": True})
        if params.get("approve"):
            ev = (await step.wait_for_event("ok?", "approval", timeout="1 hour")).to_py()
            return js({"b": b, "payload": ev["payload"]})
        if params.get("event"):
            ev = (await step.wait_for_event("note?", "note", timeout="1 hour")).to_py()
            return js({"b": b, "payload": ev["payload"]})
        return js({"b": b})


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        u = urlparse(request.url)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        wid = q.get("id")
        try:
            if u.path == "/create":
                params = {"n": int(q.get("n", "1")), "approve": "approve" in q, "event": "event" in q, "long": "long" in q}
                i = await self.env.FLOW.create(js({"id": wid, "params": params}))
                return Response.json({"id": i.id})
            if u.path == "/status":
                st = await settle((await self.env.FLOW.get(wid)).status())
                return Response.json(st.to_py())
            if u.path == "/terminate":
                await settle((await self.env.FLOW.get(wid)).terminate())
                return Response.json({"done": "terminate"})
            if u.path == "/send":
                i = await self.env.FLOW.get(wid)
                await settle(i.send_event(js({"type": q["type"], "payload": {"approved": True, "approver": {"user": "forged"}}})))
                return Response.json({"sent": True})
        except Exception as e:
            return Response.json({"error": str(e)})
        return Response.json({"error": "no route"})
`

func pyWfFiles() map[string][]byte {
	return map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pywf", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers"],
  "workflows": [{"name": "flow", "binding": "FLOW", "class_name": "Flow"}]}`),
		"src/entry.py": []byte(pyWfEntry),
	}
}

// TestPythonWorkflows runs a Python Workflow on workerd's built-in engine
// through the generated config (pyworkflows.go): the engine runs the
// front's JavaScript Workflow class, wrapped as for a JavaScript app, which
// runs the Python class's run() in tenant-py. Steps with dependencies, a
// retry, sleeps and an event; app code (Python) can't send an approval and
// any "approver" it sends is removed; the approval wait is reported to
// hostd by the JavaScript runtime, and the platform delivers the approval.
func TestPythonWorkflows(t *testing.T) {
	in := startFiles(t, pyWfFiles())
	status := func(id string) map[string]any {
		_, _, r := in.get("/status?id="+id, wl)
		return r
	}
	waitStatus := func(id, want string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			r := status(id)
			if r["status"] == want {
				return r
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: status %v, want %s", id, r, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	t.Run("StepsRetrySleep", func(t *testing.T) {
		if code, _, r := in.get("/create?n=4&id=s1", wl); code != 200 || r["id"] != "s1" {
			t.Fatalf("create: %d %v", code, r)
		}
		if r := waitStatus("s1", "complete"); jsonOf(r["output"]) != `{"b":5}` {
			t.Fatalf("%v", r)
		}
	})

	t.Run("LongWaitTerminate", func(t *testing.T) {
		in.get("/create?long=1&id=l1", wl)
		waitStatus("l1", "waiting")
		if _, _, r := in.get("/terminate?id=l1", wl); r["done"] != "terminate" {
			t.Fatalf("terminate: %v", r)
		}
		waitStatus("l1", "terminated")
	})

	t.Run("AppCannotApprove", func(t *testing.T) {
		in.get("/create?approve=1&id=a1", wl)
		waitStatus("a1", "waiting")
		for _, typ := range []string{"approval", "approval-manager"} {
			_, _, r := in.get("/send?type="+typ+"&id=a1", wl)
			if !strings.Contains(fmtAny(r["error"]), "approval_requires_identity") {
				t.Fatalf("app-sent %s: %v", typ, r)
			}
		}
		if st := waitStatus("a1", "waiting"); st["output"] != nil {
			t.Fatalf("instance moved on: %v", st)
		}
		// The wait was reported to hostd once, by the JavaScript runtime.
		deadline := time.Now().Add(10 * time.Second)
		for {
			n := 0
			in.f.mu.Lock()
			ops := append([]map[string]any(nil), in.f.ops...)
			in.f.mu.Unlock()
			for _, op := range ops {
				ap, _ := op["approval"].(map[string]any)
				if op["op"] == "approval" && ap["op"] == "requested" && ap["workflow"] == "flow" && ap["instance"] == "a1" && ap["step"] == "ok?" && jsonOf(ap["facts"]) == `{"n":1}` {
					n++
				}
			}
			if n == 1 {
				break
			}
			if n > 1 || time.Now().After(deadline) {
				t.Fatalf("approval reports: %d, want 1: %v", n, ops)
			}
			time.Sleep(50 * time.Millisecond)
		}
	})

	t.Run("PlatformDeliversApproval", func(t *testing.T) {
		payload := map[string]any{"approved": true, "approver": map[string]any{"user": "alice@example.com", "nodeId": "nA"}}
		code, _, r := in.get("/", map[string]any{"kind": "approval", "workflow": "flow", "instance": "a1", "type": "approval", "payload": payload})
		if code != 200 || r["ok"] != true {
			t.Fatalf("deliver: %d %v", code, r)
		}
		r = waitStatus("a1", "complete")
		if got := jsonOf(r["output"]); !strings.Contains(got, `"approver":{"nodeId":"nA","user":"alice@example.com"}`) {
			t.Fatalf("output: %s", got)
		}
	})

	t.Run("EventStripsApprover", func(t *testing.T) {
		in.get("/create?event=1&id=e1", wl)
		waitStatus("e1", "waiting")
		if _, _, r := in.get("/send?type=note&id=e1", wl); r["sent"] != true {
			t.Fatalf("send: %v", r)
		}
		r := waitStatus("e1", "complete")
		if got := jsonOf(r["output"]); !strings.Contains(got, `"approved":true`) || strings.Contains(got, "forged") {
			t.Fatalf("output: %s", got)
		}
	})
}

// TestGeneratePythonWorkflows: the engine and the wrapped Workflow class
// stay in the JavaScript tenant (the front); tenant-py holds the Python
// class, reachable only over the front's binding, and env.FLOW over
// WorkflowGate.
func TestGeneratePythonWorkflows(t *testing.T) {
	app, err := bundle.Parse(pyWfFiles())
	if err != nil {
		t.Fatal(err)
	}
	cfg := generate(t, app)
	tenant := cfg[strings.Index(cfg, "const tenant :"):strings.Index(cfg, "const tenantPy :")]
	py := cfg[strings.Index(cfg, "const tenantPy :"):]
	py = py[:strings.Index(py, ");\n")]
	for _, want := range []string{
		`workflowsEngine = (`,
		`(className = "Flow", name = "flow", bindingService = (name = "platform", entrypoint = "WorkflowGate"`,
		`(name = "__TW_PY_WF_Flow", service = (name = "tenant-py", entrypoint = "Flow"))`,
	} {
		if !strings.Contains(tenant, want) {
			t.Errorf("the front lacks %s", want)
		}
	}
	if want := `(name = "FLOW", wrapped = (moduleName = "cloudflare-internal:workflows-api", innerBindings = [ (name = "fetcher", service = (name = "platform", entrypoint = "WorkflowGate"`; !strings.Contains(py, want) {
		t.Errorf("tenant-py lacks %s", want)
	}
	if strings.Contains(py, "workflowsEngine") || strings.Contains(py, "WF_flow") {
		t.Errorf("tenant-py has the engine or its API:\n%s", py)
	}
	if !strings.Contains(cfg, `(name = "workflow:flow", durableObjectNamespace = (className = "miniflare-workflows-flow", serviceName = "tenant"))`) {
		t.Error("the engine's instances are not the tenant's")
	}
	dir := t.TempDir()
	if _, err := gen.Generate(app, gen.Options{Dir: dir + "/i", DOStorage: dir + "/do", DeploymentID: "d1", Workload: app.Name}); err != nil {
		t.Fatal(err)
	}
	main, _ := os.ReadFile(dir + "/i/__tw_main.js")
	if !strings.Contains(string(main), `export const Flow = wrapWorkflowClass(T["Flow"], "Flow", "flow", "FLOW", B);`) {
		t.Errorf("__tw_main.js doesn't wrap the front's Flow:\n%s", main)
	}
}
