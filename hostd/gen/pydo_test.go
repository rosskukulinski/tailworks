package gen_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// A Python app whose Agent class has a node of its own (tailnet.objects
// with tags; ADR-059). Log is internal: alarms write to it, so
// the test can see whether a killed object's alarm ran.
const pyDOEntry = `import asyncio
import json
from urllib.parse import parse_qs, urlparse

import js
from pyodide.ffi import to_js
from workers import DurableObject, Response, WorkerEntrypoint, fetch

from tailworks import tailnet


def out(v, status=200):
    return Response(json.dumps(v), status=status, headers={"content-type": "application/json"})


class Agent(DurableObject):
    async def fetch(self, request):
        u = urlparse(request.url)
        q = parse_qs(u.query)
        if u.path == "/arm":
            await self.ctx.storage.put("mode", q.get("mode", ["plain"])[0])
            await self.ctx.storage.setAlarm(js.Date.now() + int(q["ms"][0]))
            return out({"armed": True})
        if u.path == "/egress":
            r = await fetch("http://echo/x")
            return Response(await r.text())
        if u.path == "/whoami":
            return out(await tailnet(self.env, obj=self).self())
        if u.path == "/spawn":
            return out(await tailnet(self.env, obj=self).spawn("Agent", q["name"][0]))
        n = (await self.ctx.storage.get("n") or 0) + 1
        await self.ctx.storage.put("n", n)
        return out({"name": self.ctx.id.name, "n": n})

    async def hello(self, who):
        return "hello " + who + " from " + self.ctx.id.name

    async def alarm(self, info=None):
        log = self.env.LOG.getByName("log")
        await log.add(self.ctx.id.name + ":start")
        if await self.ctx.storage.get("mode") == "slow":
            # Still running when the kill comes, and sets a new alarm.
            await asyncio.sleep(1.5)
            await self.ctx.storage.setAlarm(js.Date.now() + 300)
        await log.add(self.ctx.id.name + ":end")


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
            if u.path == "/raw":
                return out({"reply": await self.env.AGENT.getByName(n).hello("raw")})
            if u.path == "/admitted":
                stub = await tailnet(self.env, request).get(self.env.AGENT, "Agent", n)
                return out({"reply": await stub.hello("worker")})
            if u.path == "/spawn":
                return out(await tailnet(self.env, request).spawn("Agent", n))
            if u.path == "/notkt":
                return out(await tailnet(self.env).admit("Agent", n))
            if u.path == "/forge":
                tw = getattr(self.env, "__TW")
                a = {"class": "Agent", "name": n, "as": {"class": "Agent", "name": "ghost-" + n}}
                r = await tw.call("admit", to_js(a, dict_converter=js.Object.fromEntries))
                return out({"forged": str(r)})
            if u.path == "/exports":
                return out({"exports": str(self.ctx.exports)})
            if u.path == "/twkill":
                stub = await tailnet(self.env, request).get(self.env.AGENT, "Agent", n)
                return out({"reply": str(await stub._tw_kill())})
            if u.path == "/log":
                return out(json.loads(await self.env.LOG.getByName("log").lines()))
        except Exception as e:
            return out({"err": str(e)})
        return out({"path": u.path})
`

func pyDOFiles() map[string][]byte {
	helper, err := os.ReadFile("../../js/packages/create-tailworks/templates/python/src/tailworks.py")
	if err != nil {
		panic(err)
	}
	return map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pydo", "main": "src/entry.py", "compatibility_date": "2026-04-01",
  "compatibility_flags": ["python_workers"],
  "durable_objects": {"bindings": [{"name": "AGENT", "class_name": "Agent"}, {"name": "LOG", "class_name": "Log"}]}}`),
		"tailworks.jsonc":  []byte(`{"tailnet": {"objects": {"Agent": {"tags": ["tag:tw-agent"]}, "Log": {"node": false}}}}`),
		"tw-bundle.json":   []byte(`{"main": "src/entry.py"}`),
		"src/entry.py":     []byte(pyDOEntry),
		"src/tailworks.py": helper,
	}
}

// TestGeneratePythonDONode: a Python class with a node is fronted by a
// platform Host_<Class>; the raw Python namespace is the platform's alone.
func TestGeneratePythonDONode(t *testing.T) {
	app, err := bundle.Parse(pyDOFiles())
	if err != nil {
		t.Fatal(err)
	}
	cfg := generate(t, app)
	tenantPy := cfg[strings.Index(cfg, "const tenantPy :"):]
	platform := cfg[strings.Index(cfg, "const platform :"):strings.Index(cfg, "const tenant :")]
	for _, c := range []struct{ in, want string }{
		{platform, `(className = "Host_Agent", uniqueKey = "tw-pydo-pyhost.Agent", enableSql = true)`},
		{platform, `(name = "PY_Agent", durableObjectNamespace = (className = "Agent", serviceName = "tenant-py"))`},
		{tenantPy, `(className = "Agent", uniqueKey = "tw-pydo-Agent", enableSql = true)`},
		{tenantPy, `(name = "AGENT", durableObjectNamespace = (className = "Host_Agent", serviceName = "platform"))`},
		{tenantPy, `(name = "LOG", durableObjectNamespace = "Log")`},
		{tenantPy, `(name = "__TW", service = (name = "platform", entrypoint = "TailnetApi"`},
		{tenantPy, `"disable_ctx_exports"`},
	} {
		if !strings.Contains(c.in, c.want) {
			t.Errorf("config lacks %s", c.want)
		}
	}
	if strings.Count(cfg, `className = "Agent", serviceName = "tenant-py"`) != 1 {
		t.Error("the raw Python namespace is bound outside the platform")
	}
}

// TestPythonDONode (#425): a Python Durable Object with a node of its own
// behind its platform Host. Calls reach it only after create admission
// (the raw binding mints nothing; tailworks.py's tailnet() admits with the
// request's ticket); its egress is the workload's; a kill stops it: every
// path answers killed, an alarm set before the kill never runs, and one
// running at the kill can't leave a new alarm behind.
func TestPythonDONode(t *testing.T) {
	in := startFiles(t, pyDOFiles())
	agent := func(name string) map[string]any { return obj("Agent", name) }
	// in.get decodes a JSON array as {"raw": text}: decode it ourselves.
	logLines := func() []string {
		t.Helper()
		code, _, b := in.getRaw("/log", wl)
		if code != 200 {
			t.Fatalf("log: %d %s", code, b)
		}
		s := strings.Trim(strings.TrimSpace(string(b)), "[]")
		var out []string
		for _, f := range strings.Split(s, ",") {
			if f = strings.Trim(strings.TrimSpace(f), `"`); f != "" {
				out = append(out, f)
			}
		}
		return out
	}
	count := func(lines []string, s string) (n int) {
		for _, l := range lines {
			if l == s {
				n++
			}
		}
		return n
	}

	t.Run("OwnNodeRoute", func(t *testing.T) {
		for i, want := range []float64{1, 2} {
			if code, _, r := in.get("/", agent("a")); code != 200 || r["name"] != "a" || r["n"] != want {
				t.Fatalf("call %d: %d %v", i, code, r)
			}
		}
		if code, _, r := in.get("/egress", agent("a")); code != 200 || r["as"] != "workload" {
			t.Fatalf("egress: %d %v (want the workload's)", code, r)
		}
	})

	t.Run("CreateAdmission", func(t *testing.T) {
		// The raw binding reaches an existing object, never a new one.
		if code, _, r := in.get("/raw?n=a", wl); code != 200 || r["reply"] != "hello raw from a" {
			t.Fatalf("raw, existing: %d %v", code, r)
		}
		if _, _, r := in.get("/raw?n=fresh1", wl); !strings.Contains(fmtAny(r["err"]), "create_not_admitted") {
			t.Fatalf("raw, new name: %v (want create_not_admitted)", r)
		}
		// tailnet(env, request) admits with the request's ticket.
		if code, _, r := in.get("/admitted?n=fresh2", wl); code != 200 || r["reply"] != "hello worker from fresh2" {
			t.Fatalf("admitted: %d %v", code, r)
		}
		var ticketed bool
		for _, o := range in.opsFor("Agent", "fresh2") {
			if _, ok := o["ticket"].(string); ok && o["op"] == "admit" {
				ticketed = true
			}
		}
		if !ticketed {
			t.Fatalf("no ticketed admit for fresh2: %v", in.opsFor("Agent", "fresh2"))
		}
		// Without the request, no ticket: hostd decides as for a public
		// request (the fake refuses a name that isn't pub-ok*).
		if _, _, r := in.get("/notkt?n=fresh3", wl); !strings.Contains(fmtAny(r["err"]), "public_create_denied") {
			t.Fatalf("no ticket: %v", r)
		}
		// Claiming to be an object hostd doesn't know admits nothing.
		if _, _, r := in.get("/forge?n=fresh4", wl); !strings.Contains(fmtAny(r["forged"]), "create_not_admitted") {
			t.Fatalf("forged as: %v", r)
		}
		for _, o := range in.opsFor("Agent", "fresh4") {
			if o["op"] == "admit" {
				t.Fatalf("a forged as reached hostd's admit: %v", o)
			}
		}
		// No way around the Host: ctx.exports is off, and the kill hook is
		// not reachable from tenant code.
		if _, _, r := in.get("/exports", wl); r["exports"] != nil || r["err"] == nil {
			t.Fatalf("ctx.exports in tenant-py: %v", r)
		}
		if _, _, r := in.get("/twkill?n=a", wl); r["reply"] != nil {
			t.Fatalf("tenant code called the kill hook: %v", r)
		}
		if code, _, r := in.get("/", agent("a")); code != 200 || r["n"] != float64(3) {
			t.Fatalf("a after the tenant calls: %d %v", code, r)
		}
	})

	t.Run("AlarmRuns", func(t *testing.T) {
		if code, _, r := in.get("/arm?ms=100", agent("al0")); code != 200 {
			t.Fatalf("arm: %d %v", code, r)
		}
		deadline := time.Now().Add(20 * time.Second)
		for count(logLines(), "al0:end") == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("alarm never ran: %v", logLines())
			}
			time.Sleep(100 * time.Millisecond)
		}
	})

	kill := func(t *testing.T, name string) {
		t.Helper()
		in.f.kill(name)
		if code, _, r := in.get("/", map[string]any{"kind": "admin", "op": "kill", "class": "Agent", "name": name, "reason": "test"}); code != 200 {
			t.Fatalf("kill %s: %d %v", name, code, r)
		}
	}

	t.Run("KillRefusesCalls", func(t *testing.T) {
		if code, _, r := in.get("/admitted?n=k1", wl); code != 200 || r["reply"] != "hello worker from k1" {
			t.Fatalf("before kill: %d %v", code, r)
		}
		kill(t, "k1")
		if code, h, r := in.get("/", agent("k1")); code != 410 || h.Get("tw-error") != "killed" {
			t.Fatalf("own route after kill: %d %v", code, r)
		}
		if _, _, r := in.get("/admitted?n=k1", wl); !strings.Contains(fmtAny(r["err"]), "killed") {
			t.Fatalf("admitted RPC after kill: %v", r)
		}
		if _, _, r := in.get("/raw?n=k1", wl); !strings.Contains(fmtAny(r["err"]), "killed") {
			t.Fatalf("raw RPC after kill: %v", r)
		}
		// Once hostd forgets the kill, the object serves its storage again.
		in.f.forget("k1")
		if code, _, r := in.get("/admitted?n=k1", wl); code != 200 || r["reply"] != "hello worker from k1" {
			t.Fatalf("after the kill was forgotten: %d %v", code, r)
		}
	})

	// An alarm set before the kill doesn't run after it.
	t.Run("KillCancelsAlarm", func(t *testing.T) {
		if code, _, r := in.get("/arm?ms=1500", agent("al1")); code != 200 {
			t.Fatalf("arm: %d %v", code, r)
		}
		kill(t, "al1")
		time.Sleep(3 * time.Second) // the alarm's time, and then some
		if l := logLines(); count(l, "al1:start") != 0 {
			t.Fatalf("a killed object's alarm ran: %v", l)
		}
	})

	// An alarm handler running at the kill sets a new alarm as it returns:
	// the new alarm doesn't run either.
	t.Run("KillDuringAlarm", func(t *testing.T) {
		if code, _, r := in.get("/arm?ms=100&mode=slow", agent("al2")); code != 200 {
			t.Fatalf("arm: %d %v", code, r)
		}
		deadline := time.Now().Add(20 * time.Second)
		for count(logLines(), "al2:start") == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("alarm never started: %v", logLines())
			}
			time.Sleep(50 * time.Millisecond)
		}
		kill(t, "al2")
		time.Sleep(3 * time.Second) // the handler's end, its new alarm's time, and then some
		if l := logLines(); count(l, "al2:start") != 1 {
			t.Fatalf("the alarm set during the kill ran: %v", l)
		}
	})
}

// TestPythonCtxExportsKept: a Python app with no class with a node keeps
// ctx.exports (disable_ctx_exports is only for apps that have one).
func TestPythonCtxExportsKept(t *testing.T) {
	files := pyDOFiles()
	files["tailworks.jsonc"] = []byte(`{"tailnet": {"objects": {"Agent": {"node": false}, "Log": {"node": false}}}}`)
	app, err := bundle.Parse(files)
	if err != nil {
		t.Fatal(err)
	}
	cfg := generate(t, app)
	if strings.Contains(cfg, "disable_ctx_exports") {
		t.Fatal("disable_ctx_exports set for an app with no class with a node")
	}
	in := startFiles(t, files)
	if code, _, r := in.get("/exports", wl); code != 200 || r["exports"] == nil || r["err"] != nil {
		t.Fatalf("ctx.exports: %d %v", code, r)
	}
}
