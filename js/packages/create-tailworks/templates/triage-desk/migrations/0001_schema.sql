-- Triage Desk schema. Applied by `tw dev` on start, and by
-- `tw d1 migrations apply triage-desk` after a deploy.

CREATE TABLE customers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  email TEXT NOT NULL,
  plan TEXT NOT NULL,            -- free | pro | business
  since TEXT NOT NULL            -- YYYY-MM-DD
);

CREATE TABLE orders (
  id TEXT PRIMARY KEY,
  customer_id TEXT NOT NULL REFERENCES customers(id),
  item TEXT NOT NULL,
  amount_cents INTEGER NOT NULL,
  refunded_cents INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,          -- paid | shipped | delivered | refunded
  created_at TEXT NOT NULL
);

CREATE TABLE kb_articles (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  body TEXT NOT NULL
);

CREATE TABLE tickets (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  customer_id TEXT NOT NULL REFERENCES customers(id),
  subject TEXT NOT NULL,
  body TEXT NOT NULL,
  -- new: waiting for the agent; triaging: the agent is working;
  -- review: proposals wait for a person; done: nothing left to decide
  status TEXT NOT NULL DEFAULT 'new',
  priority TEXT,                 -- set by the agent: low | normal | high | urgent
  category TEXT,                 -- set by the agent
  summary TEXT,                  -- set by the agent
  assignee TEXT,                 -- set when an escalation is approved
  created_by TEXT NOT NULL,      -- tailnet login (or node) that filed it
  created_at INTEGER NOT NULL
);

-- What the agent did, step by step: its notes, each tool call and result.
CREATE TABLE agent_steps (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ticket_id INTEGER NOT NULL REFERENCES tickets(id),
  run_id TEXT NOT NULL,
  kind TEXT NOT NULL,            -- text | tool_call | tool_result | error
  name TEXT,                     -- the tool's name
  content TEXT NOT NULL,         -- JSON
  created_at INTEGER NOT NULL
);
CREATE INDEX agent_steps_ticket ON agent_steps(ticket_id, id);

-- Actions the agent may not take on its own. Each waits for a person.
CREATE TABLE proposals (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ticket_id INTEGER NOT NULL REFERENCES tickets(id),
  run_id TEXT NOT NULL,
  kind TEXT NOT NULL,            -- reply | refund | escalate
  payload TEXT NOT NULL,         -- JSON: {body} | {order_id, amount_cents} | {team, note}
  rationale TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',  -- pending | approved | rejected
  decided_by TEXT,               -- tailnet login of the person who decided
  decided_at INTEGER,
  edited INTEGER NOT NULL DEFAULT 0        -- 1 when the person changed the payload
);
CREATE INDEX proposals_ticket ON proposals(ticket_id, id);

-- The conversation the customer sees: approved replies end up here.
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ticket_id INTEGER NOT NULL REFERENCES tickets(id),
  author TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
