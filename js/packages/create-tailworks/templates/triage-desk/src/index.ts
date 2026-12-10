// Triage Desk: an AI support agent with a person in the loop, on tailworks.
//
// - public/ is the page, served as static files.
// - This Worker answers /api/*. Data lives in D1 (env.DB).
// - The agent (src/agent.ts) calls an LLM through a gateway on the tailnet,
//   such as Tailscale Aperture (src/model.ts) and only *proposes* replies, refunds and
//   escalations. A person approves, edits or rejects each one here.
//
// There is no login. getCaller(req) is the caller's verified tailnet
// identity: whoever approves a refund is recorded by their tailnet login,
// and tagged nodes (servers, CI) can file tickets but never approve.
import { getCaller } from "@tailworks/tailnet";
import { checkRefund, runAgent, type Ticket } from "./agent";
import { generateTickets, MAX_GENERATE } from "./generate";
import { models, pickModel } from "./model";

type Proposal = {
  id: number;
  ticket_id: number;
  kind: "reply" | "refund" | "escalate";
  payload: string;
  status: string;
};

const error = (status: number, message: string) => Response.json({ error: message }, { status });

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    const url = new URL(req.url);
    if (!url.pathname.startsWith("/api/")) return env.ASSETS.fetch(req);

    const who = getCaller(req);
    const login = who.user?.login ?? null;
    const caller = login ?? who.hostname ?? "unknown";
    const db = env.DB;
    const path = url.pathname;
    const method = req.method;

    if (path === "/api/whoami" && method === "GET") {
      return Response.json({ login, node: who.hostname, tags: who.tags, canDecide: !!login });
    }

    if (path === "/api/config" && method === "GET") {
      return Response.json({ models: models(env), gateway: env.LLM_URL || null });
    }

    if (path === "/api/customers" && method === "GET") {
      const { results } = await db.prepare("SELECT id, name, plan FROM customers ORDER BY name").all();
      return Response.json({ customers: results });
    }

    if (path === "/api/tickets") {
      if (method === "GET") {
        const { results } = await db
          .prepare(
            `SELECT t.id, t.subject, t.status, t.priority, t.category, t.assignee, t.created_at,
                    c.name AS customer_name, c.plan AS customer_plan,
                    (SELECT count(*) FROM proposals p WHERE p.ticket_id = t.id AND p.status = 'pending') AS pending
               FROM tickets t JOIN customers c ON c.id = t.customer_id
              ORDER BY t.id DESC`,
          )
          .all();
        return Response.json({ tickets: results });
      }
      if (method === "POST") {
        // Anyone who can reach the app may file a ticket: a person, or a
        // tagged node such as a webhook relay.
        const body = await readJSON(req);
        if (body instanceof Response) return body;
        const customerId = str(body.customer_id);
        const subject = str(body.subject);
        const text = str(body.body);
        if (!customerId || !subject || !text) return error(400, "customer_id, subject and body are required");
        if (subject.length > 200 || text.length > 5000) return error(400, "subject ≤ 200 and body ≤ 5000 characters");
        const exists = await db.prepare("SELECT 1 FROM customers WHERE id = ?").bind(customerId).first();
        if (!exists) return error(400, `no customer ${customerId}`);
        const row = await db
          .prepare("INSERT INTO tickets (customer_id, subject, body, created_by, created_at) VALUES (?, ?, ?, ?, ?) RETURNING id")
          .bind(customerId, subject, text, caller, Date.now())
          .first<{ id: number }>();
        return Response.json(await ticketDetail(db, row!.id), { status: 201 });
      }
      return error(405, "use GET or POST");
    }

    // Have the LLM write new demo tickets: {count?: 1-5, model?}.
    if (path === "/api/tickets/generate" && method === "POST") {
      const opts = (await req.json().catch(() => ({}))) as { count?: unknown; model?: unknown };
      const count = Math.min(MAX_GENERATE, Math.max(1, Math.floor(Number(opts?.count) || 3)));
      const { model, name } = pickModel(env, typeof opts?.model === "string" ? opts.model : undefined);
      let drafts;
      try {
        drafts = await generateTickets(db, model, name === "scripted", count);
      } catch (err) {
        return error(502, (err as Error).message);
      }
      if (!drafts.length) return error(502, "the model's tickets were all unusable; try again");
      const now = Date.now();
      const rows = await db.batch(
        drafts.map((t, i) =>
          db
            .prepare("INSERT INTO tickets (customer_id, subject, body, created_by, created_at) VALUES (?, ?, ?, ?, ?) RETURNING id")
            .bind(t.customer_id, t.subject, t.body, `${name} for ${caller}`, now + i),
        ),
      );
      return Response.json({ created: rows.map((r) => (r.results[0] as { id: number }).id), model: name }, { status: 201 });
    }

    let m = path.match(/^\/api\/tickets\/(\d+)$/);
    if (m && method === "GET") {
      const detail = await ticketDetail(db, Number(m[1]));
      return detail ? Response.json(detail) : error(404, "no such ticket");
    }

    // Run the agent on a ticket. It runs inside this request (a few model
    // turns), and the page shows a spinner meanwhile.
    m = path.match(/^\/api\/tickets\/(\d+)\/triage$/);
    if (m && method === "POST") {
      const id = Number(m[1]);
      // The page may pick one of the allowed models: {"model": "…"}.
      const opts = (await req.json().catch(() => ({}))) as { model?: unknown };
      const { model, name } = pickModel(env, typeof opts?.model === "string" ? opts.model : undefined);
      // Claim the ticket: only one run at a time.
      const ticket = await db
        .prepare(
          "UPDATE tickets SET status = 'triaging' WHERE id = ? AND status != 'triaging' RETURNING id, customer_id, subject, body, status",
        )
        .bind(id)
        .first<Ticket>();
      if (!ticket) {
        const exists = await db.prepare("SELECT 1 FROM tickets WHERE id = ?").bind(id).first();
        return exists ? error(409, "the agent is already working on this ticket") : error(404, "no such ticket");
      }
      // A new run replaces the proposals of the last one that nobody decided.
      await db.prepare("UPDATE proposals SET status = 'superseded' WHERE ticket_id = ? AND status = 'pending'").bind(id).run();

      try {
        await runAgent(db, model, name, ticket, crypto.randomUUID());
      } catch (err) {
        return Response.json({ ...(await ticketDetail(db, id)), error: (err as Error).message }, { status: 502 });
      }
      return Response.json(await ticketDetail(db, id));
    }

    // A person's decision on one proposal.
    m = path.match(/^\/api\/proposals\/(\d+)$/);
    if (m && method === "POST") {
      if (!login) return error(403, "only people on the tailnet can approve or reject, not tagged nodes");
      const body = await readJSON(req);
      if (body instanceof Response) return body;
      return decide(db, Number(m[1]), body, login);
    }

    return error(404, "no such API route");
  },
} satisfies ExportedHandler<Env>;

// decide approves or rejects a pending proposal and, on approval, carries it
// out. body: {decision: "approve" | "reject", payload?: {...edits}}.
async function decide(db: D1Database, id: number, body: Record<string, unknown>, login: string): Promise<Response> {
  const decision = body.decision;
  if (decision !== "approve" && decision !== "reject") return error(400, 'decision must be "approve" or "reject"');

  const p = await db.prepare("SELECT id, ticket_id, kind, payload, status FROM proposals WHERE id = ?").bind(id).first<Proposal>();
  if (!p) return error(404, "no such proposal");
  if (p.status !== "pending") return error(409, `this proposal is already ${p.status}`);
  const ticket = await db
    .prepare("SELECT id, customer_id, created_by FROM tickets WHERE id = ?")
    .bind(p.ticket_id)
    .first<{ id: number; customer_id: string; created_by: string }>();
  if (!ticket) return error(404, "no such ticket");

  // The reviewer may edit what the agent proposed before approving it.
  const original = JSON.parse(p.payload) as Record<string, unknown>;
  const edits = (body.payload && typeof body.payload === "object" ? body.payload : {}) as Record<string, unknown>;
  const payload = { ...original };
  if (p.kind === "reply" && typeof edits.body === "string" && edits.body.trim()) payload.body = edits.body.trim();
  if (p.kind === "refund" && edits.amount_cents !== undefined) payload.amount_cents = Number(edits.amount_cents);
  if (p.kind === "escalate" && typeof edits.note === "string" && edits.note.trim()) payload.note = edits.note.trim();
  const edited = JSON.stringify(payload) !== JSON.stringify(original);

  const now = Date.now();
  const effects: D1PreparedStatement[] = [];

  if (decision === "approve") {
    if (p.kind === "refund") {
      // Four-eyes rule: whoever filed the ticket can't approve its refund.
      if (ticket.created_by === login) return error(403, "you filed this ticket, so someone else must approve its refund");
      const amount = Number(payload.amount_cents);
      if (!Number.isInteger(amount) || amount < 1) return error(400, "amount_cents must be a positive integer");
      try {
        await checkRefund(db, ticket.customer_id, String(payload.order_id), amount);
      } catch (err) {
        return error(409, (err as Error).message);
      }
      effects.push(
        db
          .prepare(
            `UPDATE orders SET refunded_cents = refunded_cents + ?1,
                    status = CASE WHEN refunded_cents + ?1 >= amount_cents THEN 'refunded' ELSE status END
              WHERE id = ?2 AND refunded_cents + ?1 <= amount_cents`,
          )
          .bind(amount, String(payload.order_id)),
      );
    } else if (p.kind === "reply") {
      effects.push(
        db.prepare("INSERT INTO messages (ticket_id, author, body, created_at) VALUES (?, ?, ?, ?)").bind(ticket.id, login, String(payload.body), now),
      );
    } else if (p.kind === "escalate") {
      effects.push(db.prepare("UPDATE tickets SET assignee = ? WHERE id = ?").bind(String(payload.team), ticket.id));
    }
  }

  // One atomic batch: the decision (only if the proposal is still pending),
  // its effect, and the ticket's status once nothing is left to decide.
  const results = await db.batch([
    db
      .prepare("UPDATE proposals SET status = ?, decided_by = ?, decided_at = ?, edited = ?, payload = ? WHERE id = ? AND status = 'pending'")
      .bind(decision === "approve" ? "approved" : "rejected", login, now, edited ? 1 : 0, JSON.stringify(payload), id),
    ...effects,
    db
      .prepare(
        "UPDATE tickets SET status = 'done' WHERE id = ? AND status = 'review' AND NOT EXISTS (SELECT 1 FROM proposals WHERE ticket_id = ? AND status = 'pending')",
      )
      .bind(ticket.id, ticket.id),
  ]);
  if (results[0].meta.changes !== 1) return error(409, "someone else decided this proposal first");

  return Response.json(await ticketDetail(db, ticket.id));
}

async function ticketDetail(db: D1Database, id: number) {
  const ticket = await db.prepare("SELECT * FROM tickets WHERE id = ?").bind(id).first();
  if (!ticket) return null;
  const [customer, orders, steps, proposals, messages] = await db.batch([
    db.prepare("SELECT * FROM customers WHERE id = ?").bind(ticket.customer_id),
    db.prepare("SELECT * FROM orders WHERE customer_id = ? ORDER BY created_at, id").bind(ticket.customer_id),
    db.prepare("SELECT id, run_id, kind, name, content, created_at FROM agent_steps WHERE ticket_id = ? ORDER BY id").bind(id),
    db.prepare("SELECT * FROM proposals WHERE ticket_id = ? AND status != 'superseded' ORDER BY id").bind(id),
    db.prepare("SELECT * FROM messages WHERE ticket_id = ? ORDER BY id").bind(id),
  ]);
  // Show only the latest run's steps.
  const allSteps = steps.results as { run_id: string; content: string }[];
  const lastRun = allSteps.at(-1)?.run_id;
  return {
    ticket,
    customer: customer.results[0] ?? null,
    orders: orders.results,
    steps: allSteps.filter((s) => s.run_id === lastRun).map((s) => ({ ...s, content: JSON.parse(s.content) })),
    proposals: (proposals.results as { payload: string }[]).map((p) => ({ ...p, payload: JSON.parse(p.payload) })),
    messages: messages.results,
  };
}

async function readJSON(req: Request): Promise<Record<string, unknown> | Response> {
  try {
    const v = await req.json();
    if (v && typeof v === "object" && !Array.isArray(v)) return v as Record<string, unknown>;
  } catch {}
  return error(400, "send a JSON object");
}

function str(v: unknown): string {
  return typeof v === "string" ? v.trim() : "";
}
