//go:build e2evm && (linux || darwin)

package vm

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

const pyVMDONodeEntry = `import json
from urllib.parse import parse_qs, urlparse

import js
from workers import DurableObject, Response, WorkerEntrypoint, fetch

from tailworks import get_caller, tailnet


def out(v):
    return Response(json.dumps(v), headers={"content-type": "application/json"})


class Agent(DurableObject):
    async def fetch(self, request):
        u = urlparse(request.url)
        if u.path == "/arm":
            await self.ctx.storage.setAlarm(js.Date.now() + 3000)
            return out({"armed": True})
        return out({"name": self.ctx.id.name, "caller": get_caller(request)})

    async def hello(self):
        return "hello from " + self.ctx.id.name

    async def alarm(self, info=None):
        await self.env.LOG.getByName("log").add(self.ctx.id.name)


class Log(DurableObject):
    async def add(self, s):
        lines = json.loads(await self.ctx.storage.get("l") or "[]")
        lines.append(s)
        await self.ctx.storage.put("l", json.dumps(lines))

    async def lines(self):
        return await self.ctx.storage.get("l") or "[]"


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        u = urlparse(request.url)
        n = parse_qs(u.query).get("n", [""])[0]
        try:
            if u.path == "/admitted":
                stub = await tailnet(self.env, request).get(self.env.AGENT, "Agent", n)
                return out({"reply": await stub.hello()})
            if u.path == "/raw":
                return out({"reply": await self.env.AGENT.getByName(n).hello()})
            if u.path == "/log":
                return out({"lines": json.loads(await self.env.LOG.getByName("log").lines())})
        except Exception as e:
            return out({"err": str(e)})
        return out({})
`

// TestE2EVMPythonDONode (#425, ADR-python-do-node) on the microVM tier: a
// Python Durable Object with a node of its own is created only under
// create admission, answers on its own node, and a kill refuses every
// later call and cancels its alarm.
func TestE2EVMPythonDONode(t *testing.T) {
	kernel, rootfs := os.Getenv("TW_VM_KERNEL"), os.Getenv("TW_VM_ROOTFS")
	if kernel == "" || rootfs == "" {
		t.Skip("TW_VM_KERNEL and TW_VM_ROOTFS must be set (make e2e-vm / e2e-vz)")
	}
	be, _, err := newBackend(kernel, rootfs, 2, 0, false)
	if err != nil {
		t.Fatalf("microVM backend unavailable: %v", err)
	}
	t.Cleanup(func() { be.Close() })
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	e := hostdtest.Start(t, hostdtest.Options{ControlURL: ctl.URL, Fake: fakeStatic(), Ephemeral: true, KillTombstone: 5 * time.Second,
		VM: be, Tenant: mgmtapi.Tenant{Tailnet: "ttest.ts.net", ControlURL: ctl.URL, MintMode: "static", Tier: bundle.TierMicroVM}})
	ctx := context.Background()
	client, err := nettest.NewNode(ctx, ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(e.Dir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	hc := client.HTTPClient(60 * time.Second)
	helper, err := os.ReadFile(hostdtest.Template("python") + "/src/tailworks.py")
	if err != nil {
		t.Fatal(err)
	}
	wl := e.WaitActive("pydo", e.DeployFiles(map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pydo", "main": "src/entry.py", "compatibility_date": "2026-04-01",
  "compatibility_flags": ["python_workers"],
  "durable_objects": {"bindings": [{"name": "AGENT", "class_name": "Agent"}, {"name": "LOG", "class_name": "Log"}]}}`),
		"tailworks.jsonc":  []byte(`{"tier": "microvm", "tailnet": {"tags": ["tag:tw-wl-pydo"], "objects": {"Agent": {"tags": ["tag:tw-agent"]}, "Log": {"node": false}}}}`),
		"tw-bundle.json":   []byte(`{"main": "src/entry.py"}`),
		"src/entry.py":     []byte(pyVMDONodeEntry),
		"src/tailworks.py": helper,
	}, "pydo"), 120*time.Second)
	for _, w := range e.Host.Status().Workloads {
		if w.Workload == "pydo" && w.Tier != "microvm" {
			t.Fatalf("pydo runs on tier %q, want microvm", w.Tier)
		}
	}
	waitPeer := func(ip string) {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := client.WaitPeers(wctx, ip); err != nil {
			t.Fatal(err)
		}
	}
	getJSON := func(u string) (int, map[string]any) {
		t.Helper()
		resp, err := hc.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			m = map[string]any{"raw": string(b)}
		}
		return resp.StatusCode, m
	}
	errOf := func(r map[string]any) string { s, _ := r["err"].(string); return s }
	waitPeer(wl.IP)
	base := "http://" + wl.IP

	if _, r := getJSON(base + "/raw?n=raw1"); !strings.Contains(errOf(r), "create_not_admitted") {
		t.Fatalf("raw binding, new name: %v", r)
	}
	if code, r := getJSON(base + "/admitted?n=a"); code != 200 || r["reply"] != "hello from a" {
		t.Fatalf("admitted: %d %v", code, r)
	}
	o := e.WaitObject("pydo", "Agent", "a", 60*time.Second)
	if o.IP == "" || o.IP == wl.IP {
		t.Fatalf("object a has no node of its own: %+v", o)
	}
	waitPeer(o.IP)
	if code, r := getJSON("http://" + o.IP + "/"); code != 200 || r["name"] != "a" || r["caller"] == nil {
		t.Fatalf("own node: %d %v", code, r)
	}
	if code, r := getJSON("http://" + o.IP + "/arm"); code != 200 || r["armed"] != true {
		t.Fatalf("arm: %d %v", code, r)
	}
	if killed, err := e.FM.Kill(ctx, o.ID, false, "test kill"); err != nil || len(killed) != 1 {
		t.Fatal(killed, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, r := getJSON(base + "/raw?n=a")
		if strings.Contains(errOf(r), "killed") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after kill: %v", r)
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(5 * time.Second) // past the alarm's time
	if _, r := getJSON(base + "/log"); len(r["lines"].([]any)) != 0 {
		t.Fatalf("a killed object's alarm ran: %v", r)
	}
}
