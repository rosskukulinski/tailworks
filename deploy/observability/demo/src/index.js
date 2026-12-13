// otel-demo: a workload that exercises every signal tailworks exports, so a
// new observability stack has something to show. Each route produces a
// different shape of request, log, metric and trace:
//
//   GET /                 200, one console.log
//   GET /slow             200 after 50-800 ms
//   GET /missing          404
//   GET /boom             an uncaught exception (500, outcome exception)
//   GET /counter/<name>   a Durable Object over fetch (a CLIENT and a SERVER span)
//   GET /rpc/<name>       the same object over RPC
//   GET /egress           a fetch to EGRESS_URL, a tailnet peer (an egress span)
//   GET /egress-denied    a fetch to a peer the policy hides (a refused egress)
import { DurableObject } from "cloudflare:workers";

export class Counter extends DurableObject {
  async fetch(req) {
    const n = await this.bump();
    console.log(`counter ${new URL(req.url).pathname} is now ${n}`);
    return Response.json({ n });
  }

  async bump() {
    const n = ((await this.ctx.storage.get("n")) ?? 0) + 1;
    await this.ctx.storage.put("n", n);
    return n;
  }
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export default {
  async fetch(req, env) {
    const path = new URL(req.url).pathname;
    const [, route, name = "default"] = path.split("/");
    switch (route) {
      case "":
        console.log("hello from otel-demo");
        return Response.json({ ok: true });
      case "slow": {
        const ms = 50 + Math.floor(Math.random() * 750);
        await sleep(ms);
        console.log(`slept ${ms} ms`);
        return Response.json({ sleptMs: ms });
      }
      case "boom":
        console.warn("about to throw");
        throw new Error("otel-demo: boom");
      case "counter":
        return env.COUNTER.getByName(name).fetch(req);
      case "rpc":
        return Response.json({ n: await env.COUNTER.getByName(name).bump() });
      case "egress": {
        const r = await fetch(env.EGRESS_URL);
        return Response.json({ status: r.status });
      }
      case "egress-denied": {
        const r = await fetch("http://tw-mgmt/");
        console.error(`egress refused: ${r.status} ${r.headers.get("tw-error")}`);
        return Response.json({ status: r.status, error: r.headers.get("tw-error") }, { status: 502 });
      }
      default:
        return Response.json({ error: "not_found" }, { status: 404 });
    }
  },
};
