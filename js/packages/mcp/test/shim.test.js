import { test } from "node:test";
import assert from "node:assert/strict";
import * as shim from "../dist/index.js";
import * as mcp from "@tailworks/tailnet/mcp";

// @tailworks/mcp is a re-export of @tailworks/tailnet/mcp: same bindings, so
// an app mixing both import paths shares one AsyncLocalStorage and one
// TailnetError class.
test("re-exports @tailworks/tailnet/mcp", () => {
  assert.deepEqual(Object.keys(shim).sort(), Object.keys(mcp).sort());
  for (const k of Object.keys(mcp)) assert.equal(shim[k], mcp[k], k);
});
