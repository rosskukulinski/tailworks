// #762: a late monitor "done" from the previous run must not clear
// `running` while a new start() is in flight (gen still holds the old run's).
import { test } from "node:test";
import assert from "node:assert/strict";
import { createContainer } from "../dist/container.js";

function deferred() {
  let resolve;
  const promise = new Promise((r) => (resolve = r));
  return { promise, resolve };
}

// fakeTw answers ctr ops from a script: start and monitor wait on deferreds
// the test resolves; destroy answers at once.
function fakeTw() {
  const starts = [];
  const monitors = [];
  const tw = {
    ctr(op, args) {
      if (op === "start") {
        const d = deferred();
        starts.push(d);
        return d.promise;
      }
      if (op === "monitor") {
        const d = deferred();
        monitors.push({ gen: args.gen, d });
        return d.promise;
      }
      return Promise.resolve({ ok: true, value: {} });
    },
  };
  const finishRun = (gen, reason) => {
    for (const m of monitors.filter((m) => m.gen === gen)) m.d.resolve({ ok: true, value: { done: true, exitCode: -1, reason } });
  };
  return { tw, starts, monitors, finishRun };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

for (const viaMonitor of [false, true]) {
  test("late done for the old run keeps running during a new start" + (viaMonitor ? " (monitor())" : " (watch)"), async () => {
    const f = fakeTw();
    const c = createContainer(f.tw, { waitUntil() {} }, "Ctr", {});
    c.start();
    f.starts[0].resolve({ ok: true, value: { gen: 1 } });
    await flush();
    assert.equal(c.running, true);
    let mon;
    if (viaMonitor) {
      mon = c.monitor();
      await flush();
    }
    assert.ok(f.monitors.some((m) => m.gen === 1), "watching gen 1");

    await c.destroy();
    assert.equal(c.running, false);
    c.start(); // gen 2's start op is in flight
    assert.equal(c.running, true);

    f.finishRun(1, "destroy");
    if (mon) await mon; // monitor() still ends for the run it was called on
    await flush();
    assert.equal(c.running, true, "old run's done cleared running during the new start");
    assert.throws(() => c.start(), /already running/);

    f.starts[1].resolve({ ok: true, value: { gen: 2 } });
    await flush();
    assert.equal(c.running, true);
    assert.ok(f.monitors.some((m) => m.gen === 2), "watching gen 2");

    f.finishRun(2, "exited");
    await flush();
    assert.equal(c.running, false, "gen 2's done still clears running");
  });
}

// #760: on a host without containers (tw dev, a process-only host) start()
// returns without throwing, as on Cloudflare; the start fails in the
// background, and monitor() and exec() reject with its tier_unavailable
// error (docs/containers.md "Platforms").
test("start() on a host without containers: no throw; monitor() and exec() reject with tier_unavailable", async () => {
  const tw = {
    ctr(op) {
      if (op === "start") return Promise.resolve({ ok: false, error: { code: "tier_unavailable", message: "this host does not offer containers (no microVM container backend; ADR-032 D5: no fallback)" } });
      return Promise.resolve({ ok: true, value: {} });
    },
  };
  const c = createContainer(tw, { waitUntil() {} }, "Ctr", {});
  assert.doesNotThrow(() => c.start());
  assert.equal(c.running, true, "running until the start fails");
  await assert.rejects(c.monitor(), (e) => e.code === "tier_unavailable" && /does not offer containers/.test(e.message));
  assert.equal(c.running, false);
  await assert.rejects(c.exec(["true"]), (e) => e.code === "tier_unavailable");
  await assert.rejects(c.monitor(), (e) => e.code === "tier_unavailable", "monitor() after the failed start");
});
