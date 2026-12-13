import { test } from "node:test";
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { signCaller, verifyCron, getCron, getCaller, requireCaller, CallerError } from "../dist/index.js";

// A cron run's header as hostd signs it (hostd/nodecron.go).
const key = randomBytes(32).toString("base64url");
const cronClaims = () => ({
  v: 1,
  kind: "cron",
  workload: "w",
  traceId: "t1",
  cron: { schedule: "0 3 * * *", path: "/api/cron?job=nightly", scheduledTime: 1767236400000 },
  iat: Date.now(),
  nonce: randomBytes(16).toString("base64url"),
});

test("getCron returns the run; a cron header is not a tailnet caller", () => {
  const h = signCaller(cronClaims(), key);
  const run = getCron({ headers: { "x-tw-caller": h } }, { key });
  assert.deepEqual(run, { schedule: "0 3 * * *", path: "/api/cron?job=nightly", scheduledTime: 1767236400000 });
  const h2 = signCaller(cronClaims(), key);
  assert.equal(getCaller({ headers: { "x-tw-caller": h2 } }, { key }), null);
  assert.throws(() => requireCaller({ headers: { "x-tw-caller": signCaller(cronClaims(), key) } }, { key }), CallerError);
});

test("a caller header, a forged, expired or replayed one is not a cron run", () => {
  const caller = { v: 1, caller: { nodeId: "nA" }, workload: "w", iat: Date.now() };
  assert.equal(getCron({ headers: { "x-tw-caller": signCaller(caller, key) } }, { key }), null);
  assert.equal(getCron({ headers: { "x-tw-caller": signCaller(cronClaims(), randomBytes(32)) } }, { key }), null);
  assert.equal(getCron({ headers: {} }, { key }), null);
  const old = cronClaims();
  old.iat -= 120_000;
  assert.throws(() => verifyCron(signCaller(old, key), { key }), /expired/);
  const h = signCaller(cronClaims(), key);
  assert.ok(getCron({ headers: { "x-tw-caller": h } }, { key }));
  assert.equal(getCron({ headers: { "x-tw-caller": h } }, { key }), null, "a replayed cron header is refused");
});
