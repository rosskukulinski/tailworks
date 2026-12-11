// The model behind the agent. Two implementations of one function:
//
// - aperture(): an LLM gateway on the tailnet, such as Tailscale Aperture,
//   through the Anthropic Messages API (POST /v1/messages). The fetch leaves
//   from the Worker's own tailnet node, so the gateway knows which workload
//   is calling (its tag) and meters and logs it without an API key in the
//   app. If the provider behind the model wants the client's own key, put it
//   in the LLM_API_KEY secret (`tw secret put LLM_API_KEY`).
// - scripted(): a stand-in with fixed behaviour, used when LLM_URL is empty
//   (`tw dev` and the tests), so the whole app runs with no gateway.

export type TextBlock = { type: "text"; text: string };
export type ToolUseBlock = { type: "tool_use"; id: string; name: string; input: Record<string, unknown> };
export type ToolResultBlock = { type: "tool_result"; tool_use_id: string; content: string; is_error?: boolean };
// Reasoning models (e.g. DeepSeek) also return thinking blocks. The loop
// sends them back unchanged on the next turn and doesn't show them.
export type ThinkingBlock = { type: "thinking" | "redacted_thinking"; [k: string]: unknown };
export type Block = TextBlock | ToolUseBlock | ToolResultBlock | ThinkingBlock;
export type Message = { role: "user" | "assistant"; content: string | Block[] };
export type Tool = { name: string; description: string; input_schema: Record<string, unknown> };

export type ModelRequest = {
  system: string;
  messages: Message[];
  tools: Tool[];
  // {type: "tool", name} forces a call to that tool (structured output).
  tool_choice?: { type: "auto" | "any" | "tool"; name?: string };
  max_tokens?: number;
};
export type ModelResponse = { content: Block[]; stop_reason: string };
export type Model = (req: ModelRequest) => Promise<ModelResponse>;

export type ModelEnv = { LLM_URL?: string; LLM_MODEL?: string; LLM_MODELS?: string; LLM_API_KEY?: string };

// models lists the models a person may pick on the page: LLM_MODELS
// (comma-separated), with LLM_MODEL, the default, first.
export function models(env: ModelEnv): string[] {
  if (!(env.LLM_URL ?? "").trim()) return ["scripted"];
  const list = [env.LLM_MODEL ?? "", ...(env.LLM_MODELS ?? "").split(",")].map((m) => m.trim()).filter(Boolean);
  return [...new Set(list)];
}

// pickModel returns the model to run: `wanted` if it is one of models(env),
// else the default.
export function pickModel(env: ModelEnv, wanted?: string): { model: Model; name: string } {
  const allowed = models(env);
  const name = wanted && allowed.includes(wanted) ? wanted : allowed[0];
  if (name === "scripted") return { model: scripted, name };
  if (!name) {
    const missing: Model = async () => {
      throw new Error("LLM_URL is set but LLM_MODEL is empty: set it in wrangler.jsonc vars to a model your gateway serves");
    };
    return { model: missing, name: "(no model set)" };
  }
  return { model: aperture(env.LLM_URL!.trim(), name, env.LLM_API_KEY), name };
}

function aperture(baseURL: string, model: string, apiKey?: string): Model {
  const endpoint = baseURL.replace(/\/+$/, "") + "/v1/messages";
  return async ({ system, messages, tools, tool_choice, max_tokens = 2048 }) => {
    const headers: Record<string, string> = {
      "content-type": "application/json",
      "anthropic-version": "2023-06-01",
    };
    if (apiKey) headers["x-api-key"] = apiKey;
    const res = await fetch(endpoint, {
      method: "POST",
      headers,
      body: JSON.stringify({ model, max_tokens, system, messages, tools, ...(tool_choice ? { tool_choice } : {}) }),
    });
    const text = await res.text();
    if (!res.ok) {
      // Gateway errors are JSON (Aperture's: {"error": {"message": …}}); show the
      // message to the person reviewing the ticket.
      // A tailworks refusal ({"code", "detail"}) means the call never left
      // the tailnet node: usually a missing grant to the gateway.
      let detail = text.slice(0, 300);
      let from = "the gateway";
      try {
        const j = JSON.parse(text);
        if (j?.code && j?.detail) {
          from = "tailworks";
          detail = `${j.code}: ${j.detail}`;
        } else detail = j?.error?.message ?? detail;
      } catch {}
      throw new Error(`${from} refused the call to ${model} (${res.status}): ${detail}`);
    }
    const body = JSON.parse(text) as ModelResponse;
    body.content = (body.content ?? []).filter((b) =>
      ["text", "tool_use", "thinking", "redacted_thinking"].includes(b.type),
    );
    return body;
  };
}

// --- scripted stand-in -------------------------------------------------------

let seq = 0;
const call = (name: string, input: Record<string, unknown>): ToolUseBlock => ({
  type: "tool_use",
  id: `toolu_scripted_${++seq}`,
  name,
  input,
});

// scripted plays a sensible agent for the demo tickets: it looks the customer
// up and searches the help center, then classifies the ticket and proposes
// actions from simple keyword rules.
export const scripted: Model = async ({ messages }) => {
  const first = messages[0];
  const ticket = typeof first.content === "string" ? first.content : "";
  const customerId = /customer_id: (\S+)/.exec(ticket)?.[1] ?? "";
  const lower = ticket.toLowerCase();
  const turn = messages.filter((m) => m.role === "assistant").length;

  if (turn === 0) {
    const subject = /subject: (.*)/.exec(ticket)?.[1] ?? "";
    return {
      stop_reason: "tool_use",
      content: [
        { type: "text", text: "(scripted model) Looking up the customer and the help center first." },
        call("get_customer", { customer_id: customerId }),
        call("search_help_center", { query: subject }),
      ],
    };
  }

  if (turn === 1) {
    const results = toolResults(messages);
    const customer = results.get_customer as
      | { name?: string; orders?: { id: string; item: string; amount_cents: number; refunded_cents: number; created_at: string; status: string }[] }
      | undefined;
    const firstName = (customer?.name ?? "there").split(" ")[0];
    const orders = customer?.orders ?? [];

    if (/charged|refund|twice|billing/.test(lower)) {
      // The later of two identical charges on the same day is the duplicate.
      const dup = orders.find((o, i) =>
        orders.some((p, j) => j < i && p.item === o.item && p.amount_cents === o.amount_cents && p.created_at === o.created_at),
      );
      const blocks: Block[] = [
        call("classify_ticket", { category: "billing", priority: "high", summary: "Customer reports a duplicate charge." }),
      ];
      if (dup) {
        blocks.push(
          call("propose_refund", {
            order_id: dup.id,
            amount_cents: dup.amount_cents - dup.refunded_cents,
            rationale: `${dup.id} duplicates an identical charge on ${dup.created_at}; the help center allows a full refund of a duplicate.`,
          }),
          call("propose_reply", {
            body: `Hi ${firstName},\n\nSorry about that: you were charged twice on ${dup.created_at}. We've refunded the duplicate charge of $${(dup.amount_cents / 100).toFixed(2)}; it reaches your card in 5 to 10 business days.\n\nThanks for your patience.`,
            rationale: "Confirms the refund and sets the expectation from the help center article.",
          }),
        );
      }
      return { stop_reason: "tool_use", content: blocks };
    }

    if (/503|outage|down|error/.test(lower)) {
      return {
        stop_reason: "tool_use",
        content: [
          call("classify_ticket", { category: "outage", priority: "urgent", summary: "Business customer reports API 503s in production." }),
          call("propose_escalation", {
            team: "reliability",
            note: "Business customer seeing API 503s since ~08:10 UTC, blocking production.",
            rationale: "The help center says outages for Business customers go to the reliability team.",
          }),
          call("propose_reply", {
            body: `Hi ${firstName},\n\nThanks for reporting this. I've escalated it to our reliability team as urgent. You can follow updates at status.example.com, and as a Business customer you'll receive a service credit for the affected window.`,
            rationale: "Acknowledges, escalates and mentions the service credit.",
          }),
        ],
      };
    }

    const kb = (results.search_help_center as { title: string; body: string }[] | undefined)?.[0];
    const category = /sso|sign-on|login/.test(lower) ? "account" : /ship|deliver/.test(lower) ? "shipping" : "question";
    return {
      stop_reason: "tool_use",
      content: [
        call("classify_ticket", { category, priority: "normal", summary: `Question about: ${kb?.title ?? "general"}.` }),
        call("propose_reply", {
          body: `Hi ${firstName},\n\n${kb?.body ?? "Thanks for reaching out; we're looking into it."}\n\nLet us know if there's anything else.`,
          rationale: kb ? `Answer from the help center article "${kb.title}".` : "No matching article.",
        }),
      ],
    };
  }

  return {
    stop_reason: "end_turn",
    content: [{ type: "text", text: "(scripted model) Proposals are ready for review." }],
  };
};

// toolResults maps each tool name to the parsed result of its latest call.
function toolResults(messages: Message[]): Record<string, unknown> {
  const names = new Map<string, string>();
  const out: Record<string, unknown> = {};
  for (const m of messages) {
    if (typeof m.content === "string") continue;
    for (const b of m.content) {
      if (b.type === "tool_use") names.set(b.id, b.name);
      if (b.type === "tool_result") {
        const name = names.get(b.tool_use_id);
        if (!name) continue;
        try {
          out[name] = JSON.parse(b.content);
        } catch {
          out[name] = b.content;
        }
      }
    }
  }
  return out;
}
