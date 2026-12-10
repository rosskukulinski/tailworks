//go:build e2evm && (linux || darwin)

package vm

import (
	"encoding/json"
	"testing"
	"time"
)

const pyVMWorkflowEntry = `from inspect import isawaitable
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
        n = event["payload"]["n"]

        @step.do("double")
        async def double():
            return n * 2

        @step.do("plus one", depends=[double])
        async def plus_one(d):
            return d + 1

        b = await plus_one()
        ev = (await step.wait_for_event("go", "go", timeout="1 hour")).to_py()
        return js({"b": b, "go": ev["payload"]["go"]})


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        u = urlparse(request.url)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        if u.path == "/create":
            i = await self.env.FLOW.create(js({"id": q["id"], "params": {"n": int(q["n"])}}))
            return Response.json({"id": i.id})
        if u.path == "/status":
            st = await settle((await self.env.FLOW.get(q["id"])).status())
            return Response.json(st.to_py())
        if u.path == "/go":
            await settle((await self.env.FLOW.get(q["id"])).send_event(js({"type": "go", "payload": {"go": True}})))
            return Response.json({"sent": True})
        return Response.json({"error": "no route"})
`

// TestE2EVMPythonWorkflows (issue #424): a Python Workflow on the microVM
// tier. The instance runs its steps, waits for an event, and still waits
// after its VM is killed (the instance is on the guest's encrypted DO
// volume); the event then completes it on the new VM.
func TestE2EVMPythonWorkflows(t *testing.T) {
	s := startVMSuite(t, nil)
	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pyflow", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers"],
  "workflows": [{"name": "flow", "binding": "FLOW", "class_name": "Flow"}]}`),
		"tailworks.jsonc": []byte(`{"tier": "microvm", "tailnet": {"tags": ["tag:tw-wl-pyflow"]}}`),
		"tw-bundle.json":  []byte(`{"main": "src/entry.py"}`),
		"src/entry.py":    []byte(pyVMWorkflowEntry),
	}
	base := s.waitActive("pyflow", s.e.DeployFiles(files, "pyflow"))
	status := func() map[string]any {
		_, v := s.do("GET", base+"/status?id=p1", nil)
		m, _ := v.(map[string]any)
		return m
	}
	waitStatus := func(want string, timeout time.Duration) map[string]any {
		t.Helper()
		var m map[string]any
		s.eventually(timeout, "p1 status "+want, func() bool {
			m = status()
			if m["status"] == "errored" {
				t.Fatalf("p1: %v", m)
			}
			return m["status"] == want
		})
		return m
	}
	if m := s.must("GET", base+"/create?id=p1&n=20", nil); m["id"] != "p1" {
		t.Fatalf("create: %v", m)
	}
	waitStatus("waiting", 60*time.Second)
	s.killVM("pyflow", base+"/status?id=p1")
	waitStatus("waiting", 60*time.Second)
	s.must("GET", base+"/go?id=p1", nil)
	r := waitStatus("complete", 60*time.Second)
	if b, _ := json.Marshal(r["output"]); string(b) != `{"b":41,"go":true}` {
		t.Fatalf("output %s (%v)", b, r)
	}
}
