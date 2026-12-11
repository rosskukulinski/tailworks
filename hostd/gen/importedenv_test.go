package gen_test

import (
	"strings"
	"testing"
	"time"
)

// TestImportedEnvAdmission (#355): a Worker that reaches its objects
// through the imported env (import { env } from "cloudflare:workers"), as
// the Agents SDK examples do, creates them with the ticket of the request
// being handled, in real workerd (withEnv). Work the handler leaves behind
// (waitUntil after the response) and public requests create nothing.
func TestImportedEnvAdmission(t *testing.T) {
	const js = `import { DurableObject, env } from "cloudflare:workers";
export class Room extends DurableObject {
  async fetch() { return new Response("room " + this.ctx.id.name); }
}
let late = null;
const cache = new WeakMap(); // as the Agents SDK caches its namespace map
export default {
  async fetch(req, _env, ctx) {
    const u = new URL(req.url);
    const n = u.searchParams.get("n");
    if (u.pathname === "/now") {
      const r = await env.ROOM.getByName(n).fetch("http://x/");
      return Response.json({ status: r.status, body: await r.text(), hasTW: "__TW" in env });
    }
    if (u.pathname === "/cached") {
      if (!cache.has(env)) cache.set(env, env.ROOM);
      const r = await cache.get(env).getByName(n).fetch("http://x/");
      return Response.json({ status: r.status });
    }
    if (u.pathname === "/later") {
      late = null;
      ctx.waitUntil((async () => {
        await scheduler.wait(50);
        const r = await env.ROOM.getByName(n).fetch("http://x/");
        late = { status: r.status, code: r.headers.get("tw-error") };
      })());
      return Response.json({ ok: true });
    }
    if (u.pathname === "/late") return Response.json({ late });
    return new Response("not found", { status: 404 });
  },
};
`
	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "importedenv", "main": "index.js", "compatibility_date": "2026-04-01",
  "durable_objects": {"bindings": [{"name": "ROOM", "class_name": "Room"}]}}`),
		"tailworks.jsonc": []byte(`{"tailnet": {"objects": {"Room": {"tags": ["tag:room"]}}}}`),
		"index.js":        []byte(js),
	}
	in := startFiles(t, files)

	t.Run("TicketedRequestCreates", func(t *testing.T) {
		code, _, r := in.get("/now?n=imp-1", wl)
		if code != 200 || r["status"] != float64(200) || r["body"] != "room imp-1" || r["hasTW"] != false {
			t.Fatalf("%d %v", code, r)
		}
		if !hasOp(in.opsFor("Room", "imp-1"), "admit", func(o map[string]any) bool { tk, _ := o["ticket"].(string); return strings.HasPrefix(tk, "v1.") }) {
			t.Fatalf("no ticketed admit: %v", in.opsFor("Room", "imp-1"))
		}
	})
	t.Run("CachedNamespaceAdmitsWithTheCallingRequest", func(t *testing.T) {
		// A namespace cached from the imported env by an earlier request
		// creates with the ticket of the request that calls it.
		for _, n := range []string{"imp-c1", "imp-c2"} {
			code, _, r := in.get("/cached?n="+n, wl)
			if code != 200 || r["status"] != float64(200) {
				t.Fatalf("%s: %d %v", n, code, r)
			}
		}
		code, _, r := in.getPublic("/cached?n=imp-c3", wl)
		if code != 200 || r["status"] != float64(403) || hasOp(in.opsFor("Room", "imp-c3"), "admit", nil) {
			t.Fatalf("public through the cached namespace: %d %v %v", code, r, in.opsFor("Room", "imp-c3"))
		}
	})
	t.Run("AfterTheResponseCreatesNothing", func(t *testing.T) {
		if code, _, r := in.get("/later?n=imp-late", wl); code != 200 {
			t.Fatalf("%d %v", code, r)
		}
		var late map[string]any
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			_, _, r := in.get("/late", wl)
			if l, ok := r["late"].(map[string]any); ok {
				late = l
				break
			}
		}
		if late == nil || late["status"] != float64(403) || late["code"] != "create_not_admitted" {
			t.Fatalf("late create: %v", late)
		}
		if hasOp(in.opsFor("Room", "imp-late"), "admit", nil) {
			t.Fatalf("an admit after the response: %v", in.opsFor("Room", "imp-late"))
		}
	})
	t.Run("PublicRequestCreatesNothing", func(t *testing.T) {
		code, _, r := in.getPublic("/now?n=imp-pub", wl)
		if code != 200 || r["status"] != float64(403) {
			t.Fatalf("%d %v", code, r)
		}
		if hasOp(in.opsFor("Room", "imp-pub"), "admit", nil) {
			t.Fatalf("a public request admitted through the imported env: %v", in.opsFor("Room", "imp-pub"))
		}
	})
}
