package gen

import (
	"fmt"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// Python Durable Objects with a node of their own (ADR-059,
// amends ADR-055 decision 3).
//
// The per-object wrapper is JavaScript and can't import a Python class, so
// for a Python class listed in tailnet.objects with tags the platform hosts
// a Host_<Class> DO per object (makeHost in platform.js, mode "py") in
// front of the plain Python object in tenant-py. The Host does what
// wrapPlainClass does for a JavaScript plain DO, in platform code: it
// ensures the object with hostd (create admission) before any Python code
// runs, gates every entry point on the kill mark, and is what kill, /_tw/o
// routes and the object's own node reach. The raw Python namespace is bound
// only into the platform (PY_<Class>); tenant-py's own bindings for the
// class are the Host namespace, and tenant-py runs with disable_ctx_exports,
// so Python code has no path around the Host.
//
// Egress: the Python object's fetch() leaves through tenant-py's
// globalOutbound, so it is the workload node's, as in JavaScript plain-DO
// mode.
//
// Kill: the Host can't stop a Python object (ctx.abort() from Python wedges
// tenant-py), so tenant-py's generated main module (pyKillHooks) gives each
// such class a _tw_kill method that the Host calls on a kill. It acts and
// checks nothing: it deletes the object's alarm and closes its WebSockets,
// and if an alarm handler is running it has that handler delete the alarm
// again when it returns (an alarm set mid-run). The Host repeats the call
// from its own alarm until the object reports no alarm and no running
// handler.
//
// Creation from Python code is explicit: the python template's tailworks.py
// calls the platform's TailnetApi over tenant-py's __TW binding (admit,
// spawn, kill, self), as JavaScript's guarded env and ctx.tailnet do.

// pyHostMode is a Python node class's mode in tw-config.json.
const pyHostMode = "py"

// pyNodeClasses are a Python app's classes with a node of their own,
// sorted.
func pyNodeClasses(py *bundle.App) []string {
	if !py.Python {
		return nil
	}
	var out []string
	for _, n := range py.ClassNames() {
		if py.Classes[n].Node {
			out = append(out, n)
		}
	}
	return out
}

// pyHostExports are platform.js's Host_<Class> exports for them.
func pyHostExports(py *bundle.App) string {
	var b strings.Builder
	for _, c := range pyNodeClasses(py) {
		fmt.Fprintf(&b, "export const Host_%s = makeHost(%s);\n", c, jsq(c))
	}
	return b.String()
}

// pyHostNamespaces are the platform's durableObjectNamespaces for them. The
// Host's storage (the kill mark) has a key of its own: the Python object
// keeps "tw-<workload>-<Class>", as when the class was internal.
func pyHostNamespaces(py *bundle.App, workload string) string {
	var b strings.Builder
	for _, c := range pyNodeClasses(py) {
		fmt.Fprintf(&b, "    (className = %s, uniqueKey = %s, enableSql = true),\n", cq("Host_"+c), cq("tw-"+workload+"-pyhost."+c))
	}
	return b.String()
}

// pyPlatformBindings bind the raw Python namespaces into the platform only.
func pyPlatformBindings(py *bundle.App) string {
	var b strings.Builder
	for _, c := range pyNodeClasses(py) {
		fmt.Fprintf(&b, "    (name = %s, durableObjectNamespace = (className = %s, serviceName = \"tenant-py\")),\n", cq("PY_"+c), cq(c))
	}
	return b.String()
}

// pyNamespaceBinding is tenant-py's binding for b: the platform's Host
// namespace for a node class, else the class itself.
func pyNamespaceBinding(py *bundle.App, b bundle.DOBinding) string {
	if c := py.Classes[b.Class]; c != nil && c.Node {
		return fmt.Sprintf("    (name = %s, durableObjectNamespace = (className = %s, serviceName = \"platform\")),\n", cq(b.Name), cq("Host_"+b.Class))
	}
	return fmt.Sprintf("    (name = %s, durableObjectNamespace = %s),\n", cq(b.Name), cq(b.Class))
}

// pyTailnetBinding is tenant-py's __TW: the platform's TailnetApi as the
// workload, which tailworks.py calls (admit, spawn, kill, self).
func pyTailnetBinding() string {
	return "    (name = \"__TW\", service = (name = \"platform\", entrypoint = \"TailnetApi\", props = (json = \"{\\\"kind\\\":\\\"workload\\\"}\"))),\n"
}

// pyFlags are tenant-py's compatibility flags: the app's, plus
// disable_ctx_exports when the app has a class with a node, so Python code
// can't reach that class's raw namespace around its Host. An app without
// one keeps ctx.exports (bundle.finishPython refuses enable_ctx_exports
// with a node class).
func pyFlags(py *bundle.App) []string {
	if len(pyNodeClasses(py)) == 0 {
		return py.CompatFlags
	}
	out := make([]string, 0, len(py.CompatFlags)+1)
	for _, f := range py.CompatFlags {
		if f != "disable_ctx_exports" {
			out = append(out, f)
		}
	}
	return append(out, "disable_ctx_exports")
}

// pyKillHooks is the part of tenant-py's generated main module that gives
// each node class its kill hook (see the top of this file).
func pyKillHooks(py *bundle.App) string {
	cls := pyNodeClasses(py)
	if len(cls) == 0 {
		return ""
	}
	names := make([]string, len(cls))
	for i, c := range cls {
		names[i] = fmt.Sprintf("%q", c)
	}
	return fmt.Sprintf(pyKillHooksSource, strings.Join(names, ", "))
}

const pyKillHooksSource = `

# Kill hooks for the Durable Object classes with a node of their own
# (ADR-059). The platform's Host_<Class> gates every call to the
# object; on a kill it calls _tw_kill, which acts and checks nothing: it
# deletes the object's alarm and closes its WebSockets. An alarm handler
# running at that moment deletes the alarm again as it returns, so an alarm
# it set mid-run doesn't outlive the kill.
import asyncio as _tw_asyncio


def _tw_js_call(o, js_name, py_name, *args):
    f = getattr(o, js_name, None)
    if f is None:
        f = getattr(o, py_name)
    return f(*args)


async def _tw_await(v):
    if _tw_isawaitable(v):
        return await v
    return v


async def _tw_delete_alarm(self):
    await _tw_await(_tw_js_call(self._tw_ctx.storage, "deleteAlarm", "delete_alarm"))


def _tw_hook(cls):
    init = cls.__init__

    def __init__(self, ctx, env, *args, **kwargs):
        self._tw_ctx = ctx
        self._tw_alarms = 0
        self._tw_killing = False
        self._tw_idle = None
        init(self, ctx, env, *args, **kwargs)

    cls.__init__ = __init__
    alarm = getattr(cls, "alarm", None)
    if alarm is not None:
        async def _tw_alarm(self, *args, **kwargs):
            self._tw_alarms += 1
            try:
                return await _tw_await(alarm(self, *args, **kwargs))
            finally:
                self._tw_alarms -= 1
                if self._tw_killing:
                    await _tw_delete_alarm(self)
                if self._tw_alarms == 0 and self._tw_idle is not None:
                    self._tw_idle.set()

        cls.alarm = _tw_alarm

    async def _tw_kill(self):
        # [alarm still set, alarm handlers still running]
        self._tw_killing = True
        await _tw_delete_alarm(self)
        try:
            sockets = list(_tw_js_call(self._tw_ctx, "getWebSockets", "get_websockets"))
        except Exception:
            sockets = []
        for ws in sockets:
            try:
                ws.close(1001, "killed")
            except Exception:
                pass
        if self._tw_alarms:
            self._tw_idle = _tw_asyncio.Event()
            try:
                await _tw_asyncio.wait_for(self._tw_idle.wait(), 5)
            except Exception:
                pass
            await _tw_delete_alarm(self)
        left = await _tw_await(_tw_js_call(self._tw_ctx.storage, "getAlarm", "get_alarm"))
        # getAlarm() answers a time in ms, or null (None, or Pyodide's jsnull).
        return [isinstance(left, (int, float)) and not isinstance(left, bool), self._tw_alarms]

    cls._tw_kill = _tw_kill


for _tw_k in (%s,):
    if not _tw_isclass(globals().get(_tw_k)):
        raise ImportError("tailworks: Durable Object class " + _tw_k + " is not exported by the main module")
    _tw_hook(globals()[_tw_k])
`
