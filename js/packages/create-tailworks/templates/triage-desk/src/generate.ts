// Generates new demo tickets with the LLM, so there is always something for
// the agent (and the reviewer) to work on. The model sees the real customers,
// their orders and the help center topics, and must answer through one tool
// call (tool_choice), which gives structured output we validate before saving.
import type { Model, Tool, ToolUseBlock } from "./model";

export const MAX_GENERATE = 5;

const TOOL: Tool = {
  name: "create_tickets",
  description: "Save the generated support tickets.",
  input_schema: {
    type: "object",
    properties: {
      tickets: {
        type: "array",
        items: {
          type: "object",
          properties: {
            customer_id: { type: "string", description: "One of the given customer ids." },
            subject: { type: "string", description: "A short subject line, as a customer would write it." },
            body: { type: "string", description: "The customer's message, 1 to 5 sentences." },
          },
          required: ["customer_id", "subject", "body"],
        },
      },
    },
    required: ["tickets"],
  },
};

const SYSTEM = `You write realistic inbound support tickets for a demo of a support triage agent at a
software company that sells Free, Pro and Business plans and hardware security keys.
Vary them: billing questions, refund requests (some justified by the orders, some not, some asking
for more than was paid), duplicate charges, shipping questions, how-to questions, account and SSO
issues, outages and bugs, an angry customer, a vague one. Refer to a customer's real orders when it
fits, by item, date or amount (customers don't usually know order ids), and sometimes get a detail
slightly wrong as real customers do. Write as the customer, in their voice, signed with their first
name. Don't repeat the example subjects you are given.`;

export type NewTicket = { customer_id: string; subject: string; body: string };

export async function generateTickets(db: D1Database, model: Model, scripted: boolean, count: number): Promise<NewTicket[]> {
  const [customers, orders, kb, recent] = await db.batch([
    db.prepare("SELECT id, name, plan, since FROM customers ORDER BY id"),
    db.prepare("SELECT customer_id, item, amount_cents, refunded_cents, status, created_at FROM orders ORDER BY created_at"),
    db.prepare("SELECT title FROM kb_articles"),
    db.prepare("SELECT subject FROM tickets ORDER BY id DESC LIMIT 15"),
  ]);
  const ids = new Set((customers.results as { id: string }[]).map((c) => c.id));

  let drafts: NewTicket[];
  if (scripted) {
    drafts = SAMPLES.slice().sort(() => Math.random() - 0.5).slice(0, count);
  } else {
    const prompt = [
      `Write ${count} new support tickets.`,
      `Customers: ${JSON.stringify(customers.results)}`,
      `Their orders: ${JSON.stringify(orders.results)}`,
      `Help center topics: ${(kb.results as { title: string }[]).map((k) => k.title).join("; ")}`,
      `Recent subjects (don't repeat): ${(recent.results as { subject: string }[]).map((t) => t.subject).join("; ")}`,
    ].join("\n\n");
    const res = await model({
      system: SYSTEM,
      messages: [{ role: "user", content: prompt }],
      tools: [TOOL],
      tool_choice: { type: "tool", name: TOOL.name },
      max_tokens: 4096,
    });
    const use = res.content.find((b): b is ToolUseBlock => b.type === "tool_use" && b.name === TOOL.name);
    if (!use) throw new Error("the model did not return any tickets");
    drafts = Array.isArray(use.input.tickets) ? (use.input.tickets as NewTicket[]) : [];
  }

  // Never trust model output as-is: keep only well-formed tickets for real customers.
  return drafts
    .filter((t) => t && ids.has(String(t.customer_id)) && typeof t.subject === "string" && typeof t.body === "string")
    .map((t) => ({ customer_id: String(t.customer_id), subject: t.subject.trim().slice(0, 200), body: t.body.trim().slice(0, 5000) }))
    .filter((t) => t.subject && t.body)
    .slice(0, count);
}

// What the scripted model "generates" (tw dev and the tests).
const SAMPLES: NewTicket[] = [
  { customer_id: "c_sam", subject: "Cancel and refund my Pro plan", body: "I signed up for Pro in November but barely used it. Can I get my money back? Sam" },
  { customer_id: "c_maya", subject: "Refund for the extra seats", body: "We bought 5 extra seats on Nov 20 but only need 2. Can you refund the other 3? Maya" },
  { customer_id: "c_li", subject: "Export all my data", body: "How do I download everything in my account? It's a lot of data. Thanks, Li" },
  { customer_id: "c_tomas", subject: "Still waiting on my refund", body: "You said my duplicate charge would be refunded but I don't see it yet. Tomás" },
  { customer_id: "c_maya", subject: "Dashboard very slow", body: "Since yesterday the dashboard takes 30+ seconds to load for everyone on our team. Maya" },
  { customer_id: "c_sam", subject: "Wrong amount charged?", body: "I think you charged me $58 for one key instead of a two-pack. Please check. Sam" },
];
