"""The caller's tailnet identity in a tailworks Python Worker.

tailworks checks the caller before your code runs: request.cf.tailscale.caller
is there only when hostd's seal over it verified (docs/python.md).
"""


def get_caller(request_or_ctx):
    """The verified tailnet caller as a dict with getCaller's fields
    (nodeId, tags, hostname, node, addrs, user {"login"} or None, capMap,
    objectId, traceId), or None: a public (Funnel) request, or a request
    tailworks didn't deliver.

    Pass the request in fetch(), or self.ctx in an RPC method (a call over
    a service binding), as getCaller(this.ctx) in JavaScript."""
    cf = getattr(getattr(request_or_ctx, "js_object", request_or_ctx), "cf", None)
    ts = getattr(cf, "tailscale", None) if cf else None
    if not ts:
        return None
    requester = getattr(ts, "requester", None)
    if requester and getattr(requester, "kind", None) == "public":
        return None
    caller = getattr(ts, "caller", None)
    if not caller:
        return None
    c = caller.to_py()
    if not c.get("nodeId"):
        return None
    # The same shape as getCaller in @tailworks/tailnet.
    return {
        "nodeId": c["nodeId"],
        "tags": list(c.get("tags") or []),
        "hostname": c.get("hostname", ""),
        "node": c.get("node", ""),
        "addrs": list(c.get("addrs") or []),
        "user": {"login": c["user"]} if c.get("user") else None,
        "capMap": c.get("capMap") or {},
        "objectId": getattr(cf, "objectId", None) or "",
        "traceId": getattr(cf, "traceId", None) or "",
    }


def caller_name(caller):
    """A display name for a caller: the user's login, else the hostname."""
    if not caller:
        return "anonymous"
    user = caller.get("user") or {}
    return user.get("login") or caller.get("hostname") or caller.get("nodeId")


class TailnetError(Exception):
    """A refusal from the platform, with its error code (docs/errors.md):
    create_not_admitted, killed, bad_request, …"""

    def __init__(self, code, message=""):
        super().__init__(f"[{code}] {message}")
        self.code = code
        self.message = message


def tailnet(env, request=None, *, obj=None):
    """ctx.tailnet for Python: the platform's tailnet API over env.__TW.

    In a fetch handler pass the request: its create ticket lets the Worker
    create objects, as a JavaScript Worker's guarded env does. In a Durable
    Object pass obj=self: the object acts as itself (it may create objects
    and spawn children). The platform and hostd decide every call; this is
    only how Python reaches them (docs/python.md#objects-with-a-node).

        tn = tailnet(self.env, request)
        counter = await tn.get(self.env.COUNTER, "Counter", name)
        n = await counter.increment()
    """
    return Tailnet(env, request, obj)


class Tailnet:
    def __init__(self, env, request=None, obj=None):
        self._tw = getattr(env, "__TW", None)
        self._as = None
        self._ticket = None
        if obj is not None:
            self._as = {"class": type(obj).__name__, "name": str(obj.ctx.id.name)}
        elif request is not None:
            cf = getattr(getattr(request, "js_object", request), "cf", None)
            tw = getattr(cf, "tw", None) if cf else None
            t = getattr(tw, "ticket", None) if tw else None
            if isinstance(t, str) and t:
                self._ticket = t

    async def _call(self, op, args):
        if self._tw is None:
            raise TailnetError("no_identity", "env.__TW is missing (not running on tailworks?)")
        import js
        from pyodide.ffi import to_js

        a = dict(args)
        if self._as:
            a["as"] = self._as
        elif self._ticket:
            a["ticket"] = self._ticket
        r = _py(await self._tw.call(op, to_js(a, dict_converter=js.Object.fromEntries)))
        if not r or not r.get("ok"):
            e = (r or {}).get("error") or {}
            raise TailnetError(e.get("code") or "unknown", e.get("message") or "")
        return r.get("value")

    async def admit(self, cls, name):
        """Admit (cls, name): the platform lets this request or object reach
        it, and so create it if it doesn't exist yet. Raises TailnetError
        (create_not_admitted, killed) if not."""
        return await self._call("admit", {"class": cls, "name": str(name)})

    async def get(self, ns, cls, name):
        """ns.getByName(name) after admit(cls, name): ns is the env binding
        of class cls (for example self.env.COUNTER, "Counter")."""
        await self.admit(cls, name)
        return ns.getByName(str(name))

    async def spawn(self, cls, name, caps=None, ttl=None, principal=None):
        """Create a child object with a node of its own (ctx.tailnet.spawn):
        a dict with its hostname, objectID and status."""
        a = {"class": cls, "name": str(name)}
        if caps is not None:
            a["caps"] = caps
        if ttl is not None:
            a["ttl"] = ttl
        if principal is not None:
            a["principal"] = principal
        return await self._call("spawn", a)

    async def ready(self, cls, name, timeout_ms=30000):
        """Wait until a spawned object's node is up: its view (magicDNS)."""
        return await self._call("ready", {"class": cls, "name": str(name), "timeoutMs": timeout_ms})

    async def kill(self, reason="", cascade=False, target=None):
        """Kill this object, or with target=(cls, name) one of its
        descendants (the Worker may kill any of its objects)."""
        a = {"reason": reason, "cascade": bool(cascade)}
        if target is not None:
            a["target"] = {"class": target[0], "name": str(target[1])}
        return await self._call("kill", a)

    async def self(self):
        """This object's (or the workload's) tailnet identity."""
        return await self._call("self", {})

    async def audit(self, records):
        """Add tenant notes to the audit log."""
        await self._call("audit", {"records": list(records)})


def _py(v):
    v = v.to_py() if hasattr(v, "to_py") else v
    if isinstance(v, dict):
        return {k: _py(x) for k, x in v.items()}
    if isinstance(v, list):
        return [_py(x) for x in v]
    return v
