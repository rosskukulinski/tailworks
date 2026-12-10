// A black-box test: `tw dev` runs the app (the same netd and workerd as a
// deployment, on a local control plane) and the test calls it as a tailnet
// identity from its own dev node. Needs tailworks on PATH (or TW_BIN).
// docs/testing.md has unit tests too (@tailworks/tailnet/testing, vitest).
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { startDev } from "@tailworks/tailnet/testing/dev";

let app;
before(async () => {
  app = await startDev({
    dir: fileURLToPath(new URL("..", import.meta.url)),
    callers: ["alice"],
  });
});
after(() => app?.stop());

test("a missing MCP server is a typed error", async () => {
  // tw dev runs one app, so no `mcp` workload runs next to this one: the
  // MCP service binding has no target, tailworks refuses the call with a
  // typed error, and the template returns it as its catalog response.
  const r = await app.as("alice").fetch("/?prompt=where%20is%20o1");
  assert.equal(r.status, 404);
  assert.equal(r.headers.get("tw-error"), "service_not_found");
  const body = await r.json();
  assert.equal(body.code, "service_not_found");
});
