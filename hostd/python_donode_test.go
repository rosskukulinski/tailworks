package hostd_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/internal/pyodide"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// pyDONodeEntry: a Python Worker whose Agent class has a node of its own
// (ADR-python-do-node). Log is internal; alarms write to it.
const pyDONodeEntry = `import json
from urllib.parse import parse_qs, urlparse

import js
from workers import DurableObject, Response, WorkerEntrypoint, fetch

from tailworks import get_caller, tailnet


def out(v, status=200):
    return Response(json.dumps(v), status=status, headers={"content-type": "application/json"})


class Agent(DurableObject):
    async def fetch(self, request):
        u = urlparse(request.url)
        q = parse_qs(u.query)
        try:
            if u.path == "/egress":
                r = await fetch(q["url"][0])
                return Response(await r.text(), headers={"content-type": "application/json"})
            if u.path == "/spawn":
                tn = tailnet(self.env, obj=self)
                sp = await tn.spawn("Agent", q["name"][0])
                rd = await tn.ready("Agent", q["name"][0])
                return out({"spawned": sp, "ready": rd})
            if u.path == "/arm":
                await self.ctx.storage.setAlarm(js.Date.now() + int(q["ms"][0]))
                return out({"armed": True})
        except Exception as e:
            return out({"err": str(e)})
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
            if u.path == "/spawn":
                return out(await tailnet(self.env, request).spawn("Agent", n))
            if u.path == "/kill":
                return out(await tailnet(self.env, request).kill(reason="by the worker", target=("Agent", n)))
            if u.path == "/log":
                return out({"lines": json.loads(await self.env.LOG.getByName("log").lines())})
        except Exception as e:
            return out({"err": str(e)})
        return out({"worker": True})
`

// TestPythonDONode (#425): Python Durable Objects of a class listed in
// tailnet.objects with tags get a node per object on a real (test)
// tailnet, under the host's process sandbox: reachable at their own
// address with the verified caller, egress as the workload node, created
// only under create admission (as the TestHostd and TestPublicIngress
// cases for JavaScript), spawn from the Worker and from an object, and a
// kill (mgmt's, or the Worker's through tailworks.py) that every path
// answers with killed and that cancels the object's alarm.
func TestPythonDONode(t *testing.T) {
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
	helper, err := os.ReadFile(hostdtest.Template("python") + "/src/tailworks.py")
	if err != nil {
		t.Fatal(err)
	}
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}},
		func(o *hostdtest.Options) {
			o.PyodideDir = pd
			if sb, _ := hostd.ResolveSandbox(hostd.SandboxAuto); sb != hostd.SandboxNone {
				o.Sandbox, o.InsecureSharedHost = hostd.SandboxAuto, true
			}
		})
	e := s.e
	wl := e.WaitActive("pydo", e.DeployFiles(map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pydo", "main": "src/entry.py", "compatibility_date": "2026-04-01",
  "compatibility_flags": ["python_workers"],
  "durable_objects": {"bindings": [{"name": "AGENT", "class_name": "Agent"}, {"name": "LOG", "class_name": "Log"}]}}`),
		"tailworks.jsonc":  []byte(`{"tailnet": {"tags": ["tag:ttest"], "objects": {"Agent": {"tags": ["tag:ttest"]}, "Log": {"node": false}}}}`),
		"tw-bundle.json":   []byte(`{"main": "src/entry.py"}`),
		"src/entry.py":     []byte(pyDONodeEntry),
		"src/tailworks.py": helper,
	}, "pydo"), 90*time.Second)
	s.waitPeer(wl.IP)
	wlURL := "http://" + wl.IP
	errOf := func(r map[string]any) string { s, _ := r["err"].(string); return s }

	// The first call (Pyodide's start) can take a while on a loaded host.
	var code int
	var r map[string]any
	for deadline := time.Now().Add(60 * time.Second); ; {
		code, r = s.getJSON(wlURL + "/admitted?n=a")
		if code == 200 && r["reply"] != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if code != 200 || r["reply"] != "hello from a" {
		t.Fatalf("admitted a: %d %v", code, r)
	}
	oa := e.WaitObject("pydo", "Agent", "a", 60*time.Second)
	if oa.IP == "" || oa.IP == wl.IP {
		t.Fatalf("object a has no address of its own: %+v", oa)
	}
	s.waitPeer(oa.IP)

	t.Run("OwnNode", func(t *testing.T) {
		code, r := s.getJSON("http://" + oa.IP + "/")
		if code != 200 || r["name"] != "a" || get(r, "caller", "nodeId") != s.clientID {
			t.Fatalf("direct: %d %v", code, r)
		}
		// Egress leaves as the workload node (plain-DO mode).
		code, r = s.getJSON("http://" + oa.IP + "/egress?url=http://ttest-echo/")
		if n, _ := get(r, "caller", "node").(string); code != 200 || !strings.HasPrefix(n, wl.Hostname+".") {
			t.Fatalf("egress: %d %v (want the workload node %s)", code, r, wl.Hostname)
		}
	})

	t.Run("CreateAdmission", func(t *testing.T) {
		// The raw binding mints nothing.
		if _, r := s.getJSON(wlURL + "/raw?n=raw1"); !strings.Contains(errOf(r), "create_not_admitted") {
			t.Fatalf("raw binding, new name: %v", r)
		}
		if _, ok := e.Host.Object(e.TenantID, "pydo", "Agent", "raw1"); ok {
			t.Fatal("the raw binding created Agent/raw1")
		}
		// It still reaches an existing object.
		if code, r := s.getJSON(wlURL + "/raw?n=a"); code != 200 || r["reply"] != "hello from a" {
			t.Fatalf("raw binding, existing: %d %v", code, r)
		}
		// /_tw/o/<Class>/<name> on the workload node admits with the ticket.
		if code, r := s.getJSON(wlURL + "/_tw/o/Agent/o2/"); code != 200 || r["name"] != "o2" {
			t.Fatalf("/_tw/o: %d %v", code, r)
		}
		e.WaitObject("pydo", "Agent", "o2", 60*time.Second)
	})

	t.Run("Spawn", func(t *testing.T) {
		if code, r := s.getJSON(wlURL + "/spawn?n=s1"); code != 200 || errOf(r) != "" {
			t.Fatalf("worker spawn: %d %v", code, r)
		}
		e.WaitObject("pydo", "Agent", "s1", 60*time.Second)
		code, r := s.getJSON("http://" + oa.IP + "/spawn?name=kid1")
		if code != 200 || errOf(r) != "" {
			t.Fatalf("object spawn: %d %v", code, r)
		}
		if n, _ := get(r, "ready", "magicDNS").(string); !strings.HasSuffix(n, "."+nettest.MagicDNSDomain) {
			t.Fatalf("child's MagicDNS name: %v", r)
		}
		kid := e.WaitObject("pydo", "Agent", "kid1", 30*time.Second)
		if kid.Parent != oa.ID {
			t.Fatalf("kid1's parent %q, want %q", kid.Parent, oa.ID)
		}
	})

	t.Run("KillByMgmt", func(t *testing.T) {
		if code, r := s.getJSON("http://" + oa.IP + "/arm?ms=4000"); code != 200 || r["armed"] != true {
			t.Fatalf("arm: %d %v", code, r)
		}
		if killed, err := e.FM.Kill(context.Background(), oa.ID, false, "test kill"); err != nil || len(killed) != 1 {
			t.Fatal(killed, err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			code, r := s.getJSON(wlURL + "/raw?n=a")
			if strings.Contains(errOf(r), "killed") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("raw binding after kill: %d %v", code, r)
			}
			time.Sleep(100 * time.Millisecond)
		}
		// Its own node answers object_killed (netd's tombstone).
		if code, r := s.getJSON("http://" + oa.IP + "/"); code != 410 || r["code"] != "object_killed" {
			t.Fatalf("own node after kill: %d %v", code, r)
		}
		if _, r := s.getJSON(wlURL + "/admitted?n=a"); !strings.Contains(errOf(r), "killed") {
			t.Fatalf("admitted after kill: %v", r)
		}
		if code, r := s.getJSON(wlURL + "/_tw/o/Agent/a/"); code != 410 || r["code"] != "killed" {
			t.Fatalf("/_tw/o after kill: %d %v", code, r)
		}
		// The alarm the object set before the kill never runs.
		time.Sleep(5 * time.Second)
		if _, r := s.getJSON(wlURL + "/log"); len(r["lines"].([]any)) != 0 {
			t.Fatalf("a killed object's alarm ran: %v", r)
		}
	})

	t.Run("KillByWorker", func(t *testing.T) {
		if code, r := s.getJSON(wlURL + "/kill?n=s1"); code != 200 || errOf(r) != "" {
			t.Fatalf("kill s1: %d %v", code, r)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			code, r := s.getJSON(wlURL + "/admitted?n=s1")
			if strings.Contains(errOf(r), "killed") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("s1 after the Worker's kill: %d %v", code, r)
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}
