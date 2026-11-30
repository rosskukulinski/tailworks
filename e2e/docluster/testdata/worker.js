// The e2e-do-cluster workload: one SQLite Durable Object class, Obj, with
// a facet (the shape every tailworks DO has: a root actor whose tenant
// code runs in facet "app", loaded through a Worker Loader), an alarm, and
// a stateless route. Requests: /?name=<object>&op=<op>&...
//
//   op=put&k=&v=[&pad=n]  insert or replace k (n bytes of padding)
//   op=get&k=             the value of k, or null
//   op=dump               every k:v pair, in key order
//   op=fput&k=&v= / fget  the same in the facet's own database
//   op=alarm&ms=          setAlarm(now+ms); the alarm records where it ran
//   op=fired              the alarm runs recorded so far
//   op=whoami             the instance serving the object
//   /stateless            answered without any Durable Object
//
// Every response names the instance (x-instance) that ran it.
import { DurableObject } from "cloudflare:workers";

const FACET = `
import { DurableObject } from "cloudflare:workers";
export class App extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    ctx.storage.sql.exec("CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v TEXT)");
  }
  put(k, v) {
    this.ctx.storage.sql.exec("INSERT OR REPLACE INTO kv VALUES (?, ?)", k, v);
    return v;
  }
  get(k) {
    const r = this.ctx.storage.sql.exec("SELECT v FROM kv WHERE k = ?", k).toArray();
    return r.length ? r[0].v : null;
  }
}
`;

function json(env, body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", "x-instance": env.INSTANCE },
  });
}

export class Obj extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    ctx.storage.sql.exec("CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v TEXT, pad BLOB)");
    ctx.storage.sql.exec("CREATE TABLE IF NOT EXISTS fired (at INTEGER, instance TEXT)");
  }

  facet() {
    const w = this.env.LOADER.get("facet-v1", () => ({
      compatibilityDate: "2026-04-01",
      mainModule: "facet.js",
      modules: { "facet.js": FACET },
    }));
    return this.ctx.facets.get("app", () => ({ class: w.getDurableObjectClass("App") }));
  }

  async fetch(req) {
    const u = new URL(req.url);
    const p = u.searchParams;
    const sql = this.ctx.storage.sql;
    switch (p.get("op")) {
      case "put": {
        const pad = new Uint8Array(Number(p.get("pad") ?? 0));
        sql.exec("INSERT OR REPLACE INTO kv VALUES (?, ?, ?)", p.get("k"), p.get("v"), pad);
        return json(this.env, { ok: true });
      }
      case "get": {
        const r = sql.exec("SELECT v FROM kv WHERE k = ?", p.get("k")).toArray();
        return json(this.env, { v: r.length ? r[0].v : null });
      }
      case "dump": {
        const kv = {};
        for (const r of sql.exec("SELECT k, v FROM kv ORDER BY k")) kv[r.k] = r.v;
        return json(this.env, { kv });
      }
      case "fput":
        return json(this.env, { v: await this.facet().put(p.get("k"), p.get("v")) });
      case "fget":
        return json(this.env, { v: await this.facet().get(p.get("k")) });
      case "alarm":
        await this.ctx.storage.setAlarm(Date.now() + Number(p.get("ms")));
        return json(this.env, { ok: true });
      case "fired":
        return json(this.env, { fired: sql.exec("SELECT at, instance FROM fired ORDER BY at").toArray() });
      case "whoami":
        return json(this.env, { instance: this.env.INSTANCE });
    }
    return json(this.env, { error: "bad op" }, 400);
  }

  async alarm() {
    this.ctx.storage.sql.exec("INSERT INTO fired VALUES (?, ?)", Date.now(), this.env.INSTANCE);
  }
}

export default {
  async fetch(req, env) {
    const u = new URL(req.url);
    if (u.pathname === "/stateless") return json(env, { ok: true });
    const name = u.searchParams.get("name");
    if (!name) return json(env, { error: "name required" }, 400);
    return env.OBJ.get(env.OBJ.idFromName(name)).fetch(req);
  },
};
