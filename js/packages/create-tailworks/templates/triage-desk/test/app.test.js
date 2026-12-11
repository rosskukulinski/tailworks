// Black-box tests: `tw dev --env test` runs the app with the scripted model
// and an in-memory D1 database (migrations applied at start), and the tests
// call it as two people and as a tagged node, each from its own dev node.
// Needs tailworks on PATH (or TW_BIN).
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { startDev } from "@tailworks/tailnet/testing/dev";

let app;
before(async () => {
  app = await startDev({
    dir: fileURLToPath(new URL("..", import.meta.url)),
    args: ["--env", "test"],
    callers: { alice: {}, bob: {}, relay: { tags: ["tag:webhook"] } },
  });
});
after(() => app?.stop());

const post = (caller, path, body) =>
  caller.fetch(path, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body ?? {}) });

async function newTicket(caller, customer_id, subject, body) {
  const res = await post(caller, "/api/tickets", { customer_id, subject, body });
  assert.equal(res.status, 201);
  return (await res.json()).ticket;
}

async function triage(caller, id) {
  const res = await post(caller, `/api/tickets/${id}/triage`);
  assert.equal(res.status, 200, await res.clone().text());
  return res.json();
}

test("serves the page and the seeded inbox", async () => {
  const alice = app.as("alice");
  const home = await alice.fetch("/");
  assert.equal(home.status, 200);
  assert.match(await home.text(), /Triage Desk/);

  const { tickets } = await (await alice.fetch("/api/tickets")).json();
  assert.ok(tickets.length >= 4);
  assert.ok(tickets.every((t) => t.status === "new" || t.created_at));
  const config = await (await alice.fetch("/api/config")).json();
  assert.deepEqual(config.models, ["scripted"]);
});

test("whoami: people may decide, tagged nodes may not", async () => {
  const alice = app.as("alice");
  const me = await (await alice.fetch("/api/whoami")).json();
  assert.equal(me.login, alice.login);
  assert.equal(me.canDecide, true);

  const relay = await (await app.as("relay").fetch("/api/whoami")).json();
  assert.equal(relay.login, null);
  assert.deepEqual(relay.tags, ["tag:webhook"]);
  assert.equal(relay.canDecide, false);
});

test("the agent classifies, records its trace and only proposes actions", async () => {
  const relay = app.as("relay");
  const t = await newTicket(relay, "c_tomas", "Charged twice", "I was charged twice for my Pro plan, please refund.");
  assert.match(t.created_by, /^dev-relay/); // a tagged node files by its node name

  const d = await triage(app.as("alice"), t.id);
  assert.equal(d.ticket.status, "review");
  assert.equal(d.ticket.category, "billing");
  assert.equal(d.ticket.priority, "high");
  assert.deepEqual(d.proposals.map((p) => p.kind).sort(), ["refund", "reply"]);
  assert.ok(d.proposals.every((p) => p.status === "pending"));
  assert.ok(d.steps.some((s) => s.kind === "tool_call" && s.name === "get_customer"));

  // Proposing changed nothing yet: no money moved, nothing was sent.
  assert.equal(d.messages.length, 0);
  assert.ok(d.orders.every((o) => o.refunded_cents === 0));
});

test("a tagged node can't approve; a person can, with edits", async () => {
  const t = await newTicket(app.as("bob"), "c_li", "SSO setup", "How do I turn on SSO for our Okta?");
  const d = await triage(app.as("bob"), t.id);
  const reply = d.proposals.find((p) => p.kind === "reply");

  const denied = await post(app.as("relay"), `/api/proposals/${reply.id}`, { decision: "approve" });
  assert.equal(denied.status, 403);

  const alice = app.as("alice");
  const res = await post(alice, `/api/proposals/${reply.id}`, { decision: "approve", payload: { body: "Hi Li, SSO needs the Business plan." } });
  assert.equal(res.status, 200);
  const after = await res.json();
  assert.equal(after.ticket.status, "done");
  assert.equal(after.messages.length, 1);
  assert.equal(after.messages[0].author, alice.login);
  assert.equal(after.messages[0].body, "Hi Li, SSO needs the Business plan.");
  const decided = after.proposals.find((p) => p.id === reply.id);
  assert.equal(decided.decided_by, alice.login);
  assert.equal(decided.edited, 1);

  // A proposal is decided once.
  const again = await post(alice, `/api/proposals/${reply.id}`, { decision: "reject" });
  assert.equal(again.status, 409);
});

test("refunds: never above what's left, and not approved by whoever filed the ticket", async () => {
  const alice = app.as("alice");
  const t = await newTicket(alice, "c_tomas", "Double charge", "You charged me twice on December 1st.");
  const d = await triage(alice, t.id);
  const refund = d.proposals.find((p) => p.kind === "refund");
  assert.ok(refund, "the agent proposed a refund");

  // Four-eyes: alice filed the ticket, so bob must approve.
  const own = await post(alice, `/api/proposals/${refund.id}`, { decision: "approve" });
  assert.equal(own.status, 403);

  const bob = app.as("bob");
  const tooMuch = await post(bob, `/api/proposals/${refund.id}`, { decision: "approve", payload: { amount_cents: 999999 } });
  assert.equal(tooMuch.status, 409);
  assert.match((await tooMuch.json()).error, /left to refund/);

  const ok = await post(bob, `/api/proposals/${refund.id}`, { decision: "approve" });
  assert.equal(ok.status, 200);
  const order = (await ok.json()).orders.find((o) => o.id === refund.payload.order_id);
  assert.equal(order.refunded_cents, refund.payload.amount_cents);
});

test("rejecting leaves the world unchanged", async () => {
  const bob = app.as("bob");
  const d = await triage(bob, 2); // seeded outage ticket
  const esc = d.proposals.find((p) => p.kind === "escalate");
  assert.equal(esc.payload.team, "reliability");
  const res = await post(bob, `/api/proposals/${esc.id}`, { decision: "reject" });
  const after = await res.json();
  assert.equal(after.ticket.assignee, null);
  assert.equal(after.proposals.find((p) => p.id === esc.id).status, "rejected");
});

test("bad input is refused", async () => {
  const alice = app.as("alice");
  assert.equal((await post(alice, "/api/tickets", { customer_id: "nobody", subject: "x", body: "y" })).status, 400);
  assert.equal((await post(alice, "/api/tickets", { subject: "x" })).status, 400);
  assert.equal((await post(alice, "/api/tickets/9999/triage")).status, 404);
  assert.equal((await post(alice, "/api/proposals/9999", { decision: "approve" })).status, 404);
  assert.equal((await post(alice, "/api/proposals/1", { decision: "maybe" })).status, 400);
});

test("generate writes new tickets for real customers", async () => {
  const alice = app.as("alice");
  const res = await post(alice, "/api/tickets/generate", { count: 2 });
  assert.equal(res.status, 201);
  const { created, model } = await res.json();
  assert.equal(model, "scripted");
  assert.equal(created.length, 2);
  const d = await (await alice.fetch(`/api/tickets/${created[0]}`)).json();
  assert.equal(d.ticket.status, "new");
  assert.ok(d.customer, "generated for an existing customer");
  assert.equal(d.ticket.created_by, `scripted for ${alice.login}`);

  // count is clamped to 1..5
  const many = await (await post(alice, "/api/tickets/generate", { count: 50 })).json();
  assert.ok(many.created.length <= 5);
});
