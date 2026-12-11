// #355: the imported env (import { env } from "cloudflare:workers") admits
// a create with the ticket of the request being handled, and with nothing
// else: not outside a request, not after the handler settles, not with
// another request's ticket.
import { test } from "node:test";
import assert from "node:assert/strict";
import { AsyncLocalStorage } from "node:async_hooks";
import { setTimeout as sleep } from "node:timers/promises";
import { wrapHandler, setWithEnv } from "../dist/runtime.js";

// A stand-in for workerd's cloudflare:workers env and withEnv: the
// imported env is a Proxy onto the current async context's env, or the
// base env outside any withEnv scope.
const als = new AsyncLocalStorage();
let baseEnv = {};
const importedEnv = new Proxy({}, { get: (_, p) => Reflect.get(als.getStore() ?? baseEnv, p) });
setWithEnv((e, fn) => als.run(e, fn));

// fakeHostd models hostd: "admit" with a ticket records a one-shot
// admission; without one it applies the public rules (no public.create
// here: refused). "ensure" (what the Host object does before any tenant
// code runs) creates a name only with an admission.
function fakeHostd() {
  const log = [];
  const live = new Set(["old"]);
  const admitted = new Set();
  return {
    log,
    live,
    call: async (op, args) => {
      log.push([op, args]);
      if (op === "admit") {
        if (live.has(args.name)) return { ok: true, value: { ok: true, existing: true } };
        if (typeof args.ticket === "string") {
          admitted.add(args.name);
          return { ok: true, value: { ok: true, existing: false } };
        }
        return { ok: false, error: { code: "public_create_denied", message: "no admission for " + args.name } };
      }
      return { ok: true, value: {} };
    },
    ensure(name) {
      if (live.has(name)) return true;
      if (!admitted.delete(name)) return false;
      live.add(name);
      return true;
    },
  };
}

// The raw namespace: the Host object refuses a name hostd won't ensure.
function rawNS(hd) {
  const stub = (name) => ({
    id: { name },
    name,
    async fetch() {
      if (!hd.ensure(name)) return Response.json({ code: "create_not_admitted" }, { status: 403 });
      return new Response("hello " + name);
    },
  });
  return { getByName: (n) => stub(n), idFromName: (n) => ({ name: n }), get: (id) => stub(id.name) };
}

function setup() {
  const hd = fakeHostd();
  const env = { ROOM: rawNS(hd), __TW: hd };
  baseEnv = env;
  return { hd, env };
}

const tailnet = (o, ticket) => ({
  url: "https://wl.example.ts.net/x?o=" + o,
  headers: new Headers(),
  cf: { traceId: "t", tw: { kind: "workload", ...(ticket ? { ticket } : {}) } },
});
const pub = (o) => ({
  url: "https://wl.example.ts.net/x?o=" + o,
  headers: new Headers(),
  cf: { traceId: "t", tailscale: { requester: { kind: "public", ip: "203.0.113.7" } } },
});
const nameOf = (req) => new URL(req.url).searchParams.get("o");

// The Agents SDK shape: the handler ignores its env argument.
const viaImported = {
  async fetch(req) {
    return importedEnv.ROOM.getByName(nameOf(req)).fetch(req);
  },
};
const B = { ROOM: "Room" };
const tickets = (hd) => hd.log.filter(([op]) => op === "admit").map(([, a]) => a.ticket);

test("a ticketed request creates through the imported env, with its own ticket", async () => {
  const { hd, env } = setup();
  const H = wrapHandler(viaImported, B);
  const r = await H.fetch(tailnet("n1", "tk-1"), env, {});
  assert.equal(r.status, 200);
  assert.equal(await r.text(), "hello n1");
  assert.deepEqual(tickets(hd), ["tk-1"]);
  // Inside the scope the imported env is the guarded one: no __TW.
  const seen = [];
  await wrapHandler({ fetch: async () => (seen.push("__TW" in importedEnv, importedEnv.__TW), new Response("")) }, B).fetch(tailnet("x", "tk-2"), env, {});
  assert.deepEqual(seen, [false, undefined]);
});

test("outside any request the imported env admits nothing", async () => {
  const { hd } = setup();
  const r = await importedEnv.ROOM.getByName("n2").fetch(new Request("http://x/"));
  assert.equal(r.status, 403);
  assert.deepEqual(tickets(hd), []);
  // Existing objects stay reachable.
  assert.equal((await importedEnv.ROOM.getByName("old").fetch(new Request("http://x/"))).status, 200);
});

test("a request with no ticket, and a public request, leave the imported env raw", async () => {
  const { hd, env } = setup();
  const H = wrapHandler(viaImported, B);
  assert.equal((await H.fetch(tailnet("n3"), env, {})).status, 403);
  assert.equal((await H.fetch(pub("n4"), env, {})).status, 403);
  assert.deepEqual(tickets(hd), []);
  assert.equal((await H.fetch(pub("old"), env, {})).status, 200);
});

test("a timer the handler leaves behind admits nothing once the handler settled", async () => {
  const { hd, env } = setup();
  let later;
  const H = wrapHandler(
    {
      async fetch() {
        later = (async () => {
          await sleep(5);
          const a = await importedEnv.ROOM.getByName("late").fetch(new Request("http://x/"));
          const b = await importedEnv.ROOM.getByName("old").fetch(new Request("http://x/"));
          return [a.status, b.status];
        })();
        return new Response("done");
      },
    },
    B,
  );
  assert.equal((await H.fetch(tailnet("x", "tk-late"), env, {})).status, 200);
  assert.deepEqual(await later, [403, 200]);
  assert.deepEqual(tickets(hd), [], "no admit carries the settled request's ticket");
});

test("concurrent requests never see each other's ticket", async () => {
  const { hd, env } = setup();
  let release;
  const gate = new Promise((r) => (release = r));
  const H = wrapHandler(
    {
      async fetch(req) {
        await gate; // both requests are in flight before either creates
        await sleep(nameOf(req) === "a" ? 5 : 0);
        return importedEnv.ROOM.getByName(nameOf(req)).fetch(req);
      },
    },
    B,
  );
  const ra = H.fetch(tailnet("a", "tk-a"), env, {});
  const rb = H.fetch(tailnet("b", "tk-b"), env, {});
  const rc = H.fetch(tailnet("c"), env, {}); // no ticket: must not borrow one
  release();
  const [a, b, c] = await Promise.all([ra, rb, rc]);
  assert.deepEqual([a.status, b.status, c.status], [200, 200, 403]);
  const by = Object.fromEntries(hd.log.filter(([op]) => op === "admit").map(([, x]) => [x.name, x.ticket]));
  assert.deepEqual(by, { a: "tk-a", b: "tk-b" });
});

test("a cron run's ticket admits through the imported env for the run only", async () => {
  const { hd, env } = setup();
  const H = wrapHandler(
    {
      fetch: () => new Response(""),
      async scheduled() {
        const r = await importedEnv.ROOM.getByName("cron-1").fetch(new Request("http://x/"));
        if (r.status !== 200) throw new Error("create refused: " + r.status);
      },
    },
    B,
  );
  const req = { url: "http://x/", headers: new Headers(), cf: { tw: { kind: "scheduled", cron: "* * * * *", scheduledTime: Date.now(), ticket: "tk-cron" } } };
  const r = await H.fetch(req, env, { waitUntil() {} });
  assert.equal((await r.json()).outcome, "ok");
  assert.deepEqual(tickets(hd), ["tk-cron"]);
});

test("a WorkerEntrypoint class's fetch scopes the imported env too", async () => {
  const { hd, env } = setup();
  class Base {
    constructor(ctx, env) {
      this.ctx = ctx;
      this.env = env;
    }
  }
  class W extends Base {
    async fetch(req) {
      return importedEnv.ROOM.getByName(nameOf(req)).fetch(req);
    }
  }
  const C = wrapHandler(W, B);
  const r = await new C({ waitUntil() {} }, env).fetch(tailnet("cls-1", "tk-cls"));
  assert.equal(r.status, 200);
  assert.deepEqual(tickets(hd), ["tk-cls"]);
  assert.equal((await new C({ waitUntil() {} }, env).fetch(tailnet("cls-2"))).status, 403);
});

test("a namespace a library cached from the imported env admits with the calling request's ticket", async () => {
  // The Agents SDK keeps its namespace map in a WeakMap keyed by the env
  // object; for the imported env that is one Proxy for the isolate's life.
  const { hd, env } = setup();
  const cache = new WeakMap();
  const ns = () => {
    if (!cache.has(importedEnv)) cache.set(importedEnv, importedEnv.ROOM);
    return cache.get(importedEnv);
  };
  const H = wrapHandler({ fetch: async (req) => ns().getByName(nameOf(req)).fetch(req) }, B);
  // The first request fills the cache (and creates with its ticket).
  assert.equal((await H.fetch(tailnet("c1", "tk-first"), env, {})).status, 200);
  // Later requests use the cached namespace: each admits with its own
  // ticket, a ticket-less one with none, and a public one with none.
  assert.equal((await H.fetch(tailnet("c2", "tk-second"), env, {})).status, 200);
  assert.equal((await H.fetch(tailnet("c3"), env, {})).status, 403);
  assert.equal((await H.fetch(pub("c4"), env, {})).status, 403);
  // Outside any request, too.
  assert.equal((await ns().getByName("c5").fetch(new Request("http://x/"))).status, 403);
  const by = Object.fromEntries(hd.log.filter(([op]) => op === "admit").map(([, x]) => [x.name, x.ticket]));
  assert.deepEqual(by, { c1: "tk-first", c2: "tk-second" });
});
