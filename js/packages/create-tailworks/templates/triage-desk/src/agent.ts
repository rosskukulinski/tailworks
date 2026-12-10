// The triage agent: a tool-use loop over one ticket.
//
// Read-only tools (get_customer, search_help_center, find_similar_tickets)
// run immediately. classify_ticket is low-risk, so the agent applies it on
// its own. Anything a customer would notice (a reply, a refund, an
// escalation) is only *proposed*: it is stored in D1 as a pending proposal,
// and nothing happens until a person approves it (see decide() in index.ts).
// Every step is stored too, so the reviewer sees why the agent proposed what
// it did.
import type { Block, Message, Model, Tool, ToolResultBlock, ToolUseBlock } from "./model";

const MAX_TURNS = 8;

const SYSTEM = `You are the triage agent for a software company's support desk.
For each ticket:
1. Call get_customer and search_help_center first. Use find_similar_tickets when it could help.
2. Call classify_ticket exactly once.
3. Propose the actions that resolve the ticket. You cannot act on the customer's behalf yourself:
   propose_reply, propose_refund and propose_escalation each create a proposal that a person on the
   support team approves, edits or rejects.
Rules:
- Follow the help center. Never invent policy, prices, dates or order numbers.
- Never refund more than what is left on an order. Refunds over $500 go to the billing team as an
  escalation instead of a refund.
- A reply must not promise anything you have not also proposed (for example a refund).
- Replies are plain text, friendly and short, addressed to the customer by first name.
When you are done, write one or two sentences for the reviewer and stop.`;

export const TOOLS: Tool[] = [
  {
    name: "get_customer",
    description: "The customer's profile (name, plan, customer since) and their orders with amounts in cents.",
    input_schema: {
      type: "object",
      properties: { customer_id: { type: "string" } },
      required: ["customer_id"],
    },
  },
  {
    name: "search_help_center",
    description: "Search the help center articles. Returns the best matches with their full text.",
    input_schema: {
      type: "object",
      properties: { query: { type: "string" } },
      required: ["query"],
    },
  },
  {
    name: "find_similar_tickets",
    description: "Earlier tickets that look like this one, with how they were classified and resolved.",
    input_schema: {
      type: "object",
      properties: { query: { type: "string" } },
      required: ["query"],
    },
  },
  {
    name: "classify_ticket",
    description: "Set the ticket's category, priority and a one-sentence summary. Applied immediately.",
    input_schema: {
      type: "object",
      properties: {
        category: { type: "string", enum: ["billing", "outage", "account", "shipping", "question", "other"] },
        priority: { type: "string", enum: ["low", "normal", "high", "urgent"] },
        summary: { type: "string" },
      },
      required: ["category", "priority", "summary"],
    },
  },
  {
    name: "propose_reply",
    description: "Propose a reply to the customer. A person reviews (and may edit) it before it is sent.",
    input_schema: {
      type: "object",
      properties: {
        body: { type: "string", description: "The reply, plain text." },
        rationale: { type: "string", description: "Why this reply, for the reviewer." },
      },
      required: ["body", "rationale"],
    },
  },
  {
    name: "propose_refund",
    description: "Propose refunding part or all of one of the customer's orders. A person approves it before money moves.",
    input_schema: {
      type: "object",
      properties: {
        order_id: { type: "string" },
        amount_cents: { type: "integer", minimum: 1 },
        rationale: { type: "string" },
      },
      required: ["order_id", "amount_cents", "rationale"],
    },
  },
  {
    name: "propose_escalation",
    description: "Propose handing the ticket to a specialist team. A person approves it before it is assigned.",
    input_schema: {
      type: "object",
      properties: {
        team: { type: "string", enum: ["billing", "reliability", "engineering", "sales"] },
        note: { type: "string", description: "What the team needs to know." },
        rationale: { type: "string" },
      },
      required: ["team", "note", "rationale"],
    },
  },
];

export type Ticket = {
  id: number;
  customer_id: string;
  subject: string;
  body: string;
  status: string;
};

// runAgent triages one ticket. The caller has already moved the ticket to
// "triaging"; runAgent leaves it in "review" (proposals wait), "done"
// (nothing to decide) or, after an error, "new" so it can be retried.
export async function runAgent(db: D1Database, model: Model, modelName: string, ticket: Ticket, runId: string): Promise<void> {
  const step = (kind: string, name: string | null, content: unknown) =>
    db
      .prepare("INSERT INTO agent_steps (ticket_id, run_id, kind, name, content, created_at) VALUES (?, ?, ?, ?, ?, ?)")
      .bind(ticket.id, runId, kind, name, JSON.stringify(content), Date.now())
      .run();

  const messages: Message[] = [
    {
      role: "user",
      content: `New support ticket #${ticket.id}\ncustomer_id: ${ticket.customer_id}\nsubject: ${ticket.subject}\n\n${ticket.body}`,
    },
  ];

  await step("start", null, { model: modelName });
  try {
    for (let turn = 0; turn < MAX_TURNS; turn++) {
      const res = await model({ system: SYSTEM, messages, tools: TOOLS });
      for (const b of res.content) if (b.type === "text" && b.text.trim()) await step("text", null, { text: b.text });

      const uses = res.content.filter((b): b is ToolUseBlock => b.type === "tool_use");
      if (uses.length === 0) break;

      const results: ToolResultBlock[] = [];
      for (const use of uses) {
        await step("tool_call", use.name, use.input);
        let content: string;
        let isError = false;
        try {
          content = JSON.stringify(await runTool(db, ticket, runId, use));
        } catch (err) {
          // A refused tool call goes back to the model as an error, so it
          // can correct itself (e.g. a refund above what's left on an order).
          content = (err as Error).message;
          isError = true;
        }
        await step("tool_result", use.name, isError ? { error: content } : JSON.parse(content));
        results.push({ type: "tool_result", tool_use_id: use.id, content, ...(isError ? { is_error: true } : {}) });
      }
      messages.push({ role: "assistant", content: res.content as Block[] });
      messages.push({ role: "user", content: results });
      if (turn === MAX_TURNS - 1) await step("error", null, { error: `stopped after ${MAX_TURNS} turns` });
    }
  } catch (err) {
    await step("error", null, { error: (err as Error).message });
    await db.prepare("UPDATE tickets SET status = 'new' WHERE id = ?").bind(ticket.id).run();
    throw err;
  }

  const pending = await db
    .prepare("SELECT count(*) AS n FROM proposals WHERE ticket_id = ? AND status = 'pending'")
    .bind(ticket.id)
    .first<number>("n");
  await db
    .prepare("UPDATE tickets SET status = ? WHERE id = ?")
    .bind(pending ? "review" : "done", ticket.id)
    .run();
}

async function runTool(db: D1Database, ticket: Ticket, runId: string, use: ToolUseBlock): Promise<unknown> {
  const input = use.input ?? {};
  const str = (k: string) => {
    const v = input[k];
    if (typeof v !== "string" || !v.trim()) throw new Error(`${k} is required`);
    return v.trim();
  };

  switch (use.name) {
    case "get_customer": {
      const id = str("customer_id");
      const customer = await db.prepare("SELECT id, name, email, plan, since FROM customers WHERE id = ?").bind(id).first();
      if (!customer) throw new Error(`no customer ${id}`);
      const { results: orders } = await db
        .prepare("SELECT id, item, amount_cents, refunded_cents, status, created_at FROM orders WHERE customer_id = ? ORDER BY created_at, id")
        .bind(id)
        .all();
      return { ...customer, orders };
    }

    case "search_help_center": {
      const { results } = await db.prepare("SELECT id, title, body FROM kb_articles").all<{ id: string; title: string; body: string }>();
      return rank(results, str("query"), (a) => `${a.title}\t${a.body}`).slice(0, 3);
    }

    case "find_similar_tickets": {
      const { results } = await db
        .prepare("SELECT id, subject, category, priority, summary, status, assignee FROM tickets WHERE id != ? AND summary IS NOT NULL")
        .bind(ticket.id)
        .all<{ subject: string; summary: string }>();
      return rank(results, str("query"), (t) => `${t.subject}\t${t.summary}`).slice(0, 3);
    }

    case "classify_ticket": {
      const category = str("category");
      const priority = str("priority");
      if (!["low", "normal", "high", "urgent"].includes(priority)) throw new Error("priority must be low, normal, high or urgent");
      await db
        .prepare("UPDATE tickets SET category = ?, priority = ?, summary = ? WHERE id = ?")
        .bind(category, priority, str("summary"), ticket.id)
        .run();
      return { ok: true };
    }

    case "propose_reply":
      return propose(db, ticket.id, runId, "reply", { body: str("body") }, str("rationale"));

    case "propose_refund": {
      const orderId = str("order_id");
      const amount = Number(input.amount_cents);
      if (!Number.isInteger(amount) || amount < 1) throw new Error("amount_cents must be a positive integer");
      // Guardrail: the agent can only propose a refund the system could pay.
      await checkRefund(db, ticket.customer_id, orderId, amount);
      return propose(db, ticket.id, runId, "refund", { order_id: orderId, amount_cents: amount }, str("rationale"));
    }

    case "propose_escalation":
      return propose(db, ticket.id, runId, "escalate", { team: str("team"), note: str("note") }, str("rationale"));

    default:
      throw new Error(`unknown tool ${use.name}`);
  }
}

async function propose(db: D1Database, ticketId: number, runId: string, kind: string, payload: unknown, rationale: string) {
  const row = await db
    .prepare("INSERT INTO proposals (ticket_id, run_id, kind, payload, rationale) VALUES (?, ?, ?, ?, ?) RETURNING id")
    .bind(ticketId, runId, kind, JSON.stringify(payload), rationale)
    .first<{ id: number }>();
  return { proposal_id: row?.id, status: "pending human approval" };
}

// checkRefund throws unless the order belongs to the customer and has at
// least amount cents left to refund. Used when the agent proposes a refund
// and again when a person approves it.
export async function checkRefund(db: D1Database, customerId: string, orderId: string, amount: number): Promise<void> {
  const order = await db
    .prepare("SELECT customer_id, amount_cents, refunded_cents FROM orders WHERE id = ?")
    .bind(orderId)
    .first<{ customer_id: string; amount_cents: number; refunded_cents: number }>();
  if (!order || order.customer_id !== customerId) throw new Error(`order ${orderId} is not one of this customer's orders`);
  const left = order.amount_cents - order.refunded_cents;
  if (amount > left) throw new Error(`order ${orderId} has only ${left} cents left to refund, not ${amount}`);
}

// rank orders items by the query words they contain: a word in the title
// (the text before the first tab) counts twice. Filler words are skipped.
// A real help center would use full-text or vector search.
const STOP = new Set(["the", "and", "for", "with", "this", "that", "from", "have", "has", "our", "your", "you", "plan", "since", "please", "customer"]);

function rank<T>(items: T[], query: string, text: (t: T) => string): T[] {
  const words = [...new Set(query.toLowerCase().match(/[a-z0-9]{3,}/g) ?? [])].filter((w) => !STOP.has(w));
  return items
    .map((item) => {
      const [title, ...rest] = text(item).toLowerCase().split("\t");
      const body = rest.join(" ");
      const score = words.reduce((n, w) => n + (title.includes(w) ? 2 : 0) + (body.includes(w) ? 1 : 0), 0);
      return { item, score };
    })
    .filter((x) => x.score > 0)
    .sort((a, b) => b.score - a.score)
    .map((x) => x.item);
}
