// Triage Desk page: plain DOM, talks to the Worker's /api/*.
const $ = (sel, el = document) => el.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const money = (cents) => `$${(Number(cents) / 100).toFixed(2)}`;
const when = (ms) => new Date(Number(ms)).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });

let me = null;
let modelList = [];
let chosenModel = localStorage.getItem("model");
let current = null; // the open ticket's id
let busy = false;

async function api(path, init) {
  const res = await fetch(path, {
    ...init,
    headers: init?.body ? { "content-type": "application/json" } : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok && !data.ticket) throw new Error(data.error || `${res.status}`);
  return data;
}

async function boot() {
  const [who, config] = await Promise.all([api("/api/whoami"), api("/api/config")]);
  me = who;
  $("#me").innerHTML = who.login
    ? `Signed in by the tailnet as <strong>${esc(who.login)}</strong>`
    : `<strong>${esc(who.node)}</strong> · ${esc(who.tags.join(", "))} <span class="muted">(read-only: tagged node)</span>`;
  modelList = config.models;
  if (!modelList.includes(chosenModel)) chosenModel = modelList[0];
  const scriptedOnly = modelList[0] === "scripted";
  $("#model").textContent = scriptedOnly ? "scripted model (no gateway)" : "LLM via your gateway";
  $("#model").classList.toggle("warn", scriptedOnly);

  $("#new-ticket").onclick = openNew;
  $("#generate").onclick = generate;
  $("#done-group").open = localStorage.getItem("doneOpen") === "1";
  $("#done-group").addEventListener("toggle", (e) => localStorage.setItem("doneOpen", e.target.open ? "1" : "0"));
  $("#new-form").addEventListener("submit", createTicket);
  window.addEventListener("hashchange", () => openTicket(Number(location.hash.slice(1)) || null));

  await loadList();
  const fromHash = Number(location.hash.slice(1));
  if (fromHash) openTicket(fromHash);
  setInterval(() => !busy && loadList(), 10000);
}

// The inbox: open tickets on top, newest first; done ones in a collapsed
// group below.
async function loadList() {
  const { tickets } = await api("/api/tickets");
  const open = tickets.filter((t) => t.status !== "done");
  const done = tickets.filter((t) => t.status === "done");
  $("#tickets").innerHTML = open.length ? open.map(ticketItem).join("") : `<li class="muted small inbox-empty">Nothing open. Generate a few tickets?</li>`;
  $("#done-tickets").innerHTML = done.map(ticketItem).join("");
  $("#done-count").textContent = done.length;
  $("#done-group").hidden = done.length === 0;
  // Keep the open ticket visible even when it's in the collapsed group.
  if (done.some((t) => t.id === current)) $("#done-group").open = true;
}

function ticketItem(t) {
  return `
      <li><a href="#${t.id}" class="ticket ${t.id === current ? "active" : ""} ${t.status === "done" ? "is-done" : ""}">
        <div class="row between">
          <span class="subject">${esc(t.subject)}</span>
          ${t.priority && t.status !== "done" ? `<span class="prio ${esc(t.priority)}">${esc(t.priority)}</span>` : ""}
        </div>
        <div class="row between small">
          <span class="muted">#${t.id} · ${esc(t.customer_name)}</span>
          ${statusChip(t.status, t.pending)}
        </div>
      </a></li>`;
}

async function generate() {
  const btn = $("#generate");
  const note = $("#gen-note");
  btn.disabled = true;
  btn.innerHTML = `<span class="spinner"></span> Writing…`;
  note.hidden = false;
  note.textContent = `${chosenModel} is writing 3 new tickets…`;
  busy = true;
  try {
    const { created, model } = await api("/api/tickets/generate", {
      method: "POST",
      body: JSON.stringify({ count: 3, model: chosenModel }),
    });
    note.textContent = `${model} wrote ${created.length} new ticket${created.length === 1 ? "" : "s"}.`;
    await loadList();
    for (const id of created) document.querySelector(`a[href="#${id}"]`)?.classList.add("fresh");
  } catch (err) {
    note.textContent = `Couldn't generate tickets: ${err.message}`;
  } finally {
    busy = false;
    btn.disabled = false;
    btn.textContent = "✨ Generate";
    setTimeout(() => (note.hidden = true), 6000);
  }
}

function statusChip(status, pending) {
  const label =
    { new: "new", triaging: "agent working…", review: `${pending} to review`, done: "done" }[status] ?? status;
  return `<span class="chip ${esc(status)}">${esc(label)}</span>`;
}

async function openTicket(id) {
  current = id;
  loadList();
  if (!id) return;
  try {
    render(await api(`/api/tickets/${id}`));
  } catch (err) {
    $("#detail").innerHTML = `<div class="empty">${esc(err.message)}</div>`;
  }
}

function render(d, errorMsg) {
  const { ticket: t, customer: c } = d;
  const canRun = t.status !== "triaging";
  $("#detail").innerHTML = `
    <article>
      <header class="ticket-head">
        <div>
          <h2>${esc(t.subject)}</h2>
          <p class="muted">#${t.id} · ${esc(c?.name)} · <span class="plan">${esc(c?.plan)}</span> · filed by ${esc(t.created_by)} · ${when(t.created_at)}</p>
        </div>
        <div class="row">
          ${statusChip(t.status, d.proposals.filter((p) => p.status === "pending").length)}
          ${t.priority ? `<span class="prio ${esc(t.priority)}">${esc(t.priority)}</span>` : ""}
          ${t.category ? `<span class="chip">${esc(t.category)}</span>` : ""}
          ${t.assignee ? `<span class="chip assignee">→ ${esc(t.assignee)}</span>` : ""}
        </div>
      </header>

      <div class="card message"><p>${esc(t.body)}</p></div>

      ${t.summary ? `<p class="summary"><strong>Agent's summary:</strong> ${esc(t.summary)}</p>` : ""}

      <div class="row">
        <button class="btn primary" id="run" ${canRun ? "" : "disabled"}>
          ${t.status === "new" ? "Triage with the agent" : "Run the agent again"}
        </button>
        <select id="model-select" class="select" title="The model the agent uses, through the LLM gateway">
          ${modelList.map((m) => `<option ${m === chosenModel ? "selected" : ""}>${esc(m)}</option>`).join("")}
        </select>
        <span class="muted small" id="run-note"></span>
      </div>
      ${errorMsg ? `<div class="card error"><strong>The agent stopped:</strong> ${esc(errorMsg)}</div>` : ""}

      ${d.proposals.length ? `<h3>Proposed actions</h3><div class="proposals">${d.proposals.map(proposalCard).join("")}</div>` : ""}

      ${
        d.messages.length
          ? `<h3>Sent to the customer</h3>${d.messages
              .map((m) => `<div class="card sent"><div class="muted small">${esc(m.author)} · ${when(m.created_at)}</div><p>${esc(m.body)}</p></div>`)
              .join("")}`
          : ""
      }

      ${d.steps.length ? `<details class="trace" ${t.status === "review" ? "" : "open"}><summary>Agent trace (${d.steps.length} steps)</summary><ol>${d.steps.map(stepItem).join("")}</ol></details>` : ""}

      <h3>Orders</h3>
      <table class="orders">
        <thead><tr><th>Order</th><th>Item</th><th>Date</th><th class="num">Amount</th><th class="num">Refunded</th><th>Status</th></tr></thead>
        <tbody>${d.orders
          .map(
            (o) => `<tr><td>${esc(o.id)}</td><td>${esc(o.item)}</td><td>${esc(o.created_at)}</td>
              <td class="num">${money(o.amount_cents)}</td><td class="num">${o.refunded_cents ? money(o.refunded_cents) : "—"}</td><td>${esc(o.status)}</td></tr>`,
          )
          .join("")}</tbody>
      </table>
    </article>`;

  $("#run").onclick = () => triage(t.id);
  $("#model-select").onchange = (e) => localStorage.setItem("model", (chosenModel = e.target.value));
  for (const card of document.querySelectorAll(".proposal[data-id]")) {
    const id = Number(card.dataset.id);
    $(".approve", card)?.addEventListener("click", () => decide(id, "approve", card));
    $(".reject", card)?.addEventListener("click", () => decide(id, "reject", card));
  }
}

function proposalCard(p) {
  const pending = p.status === "pending";
  const can = pending && me?.canDecide;
  const ro = can ? "" : "readonly";
  let body = "";
  if (p.kind === "reply") {
    body = `<textarea class="edit" name="body" rows="7" ${ro}>${esc(p.payload.body)}</textarea>`;
  } else if (p.kind === "refund") {
    body = `<div class="row">Refund order <strong>${esc(p.payload.order_id)}</strong>
      <label class="inline">$ <input class="edit" name="amount" type="number" min="0.01" step="0.01" value="${(p.payload.amount_cents / 100).toFixed(2)}" ${ro}></label></div>`;
  } else if (p.kind === "escalate") {
    body = `<div>Assign to <strong>${esc(p.payload.team)}</strong></div>
      <textarea class="edit" name="note" rows="3" ${ro}>${esc(p.payload.note)}</textarea>`;
  }
  const title = { reply: "Reply to customer", refund: "Refund", escalate: "Escalate" }[p.kind] ?? p.kind;
  const footer = pending
    ? can
      ? `<div class="row end"><button class="btn ghost reject">Reject</button><button class="btn primary approve">Approve${p.kind === "reply" ? " & send" : ""}</button></div>`
      : `<p class="muted small">Waiting for a person on the tailnet to decide.</p>`
    : `<p class="decided ${esc(p.status)}">${esc(p.status)} by <strong>${esc(p.decided_by)}</strong>${p.edited ? " (edited)" : ""} · ${when(p.decided_at)}</p>`;
  return `
    <div class="card proposal ${esc(p.kind)} ${esc(p.status)}" data-id="${pending ? p.id : ""}">
      <div class="row between"><h4>${esc(title)}</h4><span class="muted small">proposal #${p.id}</span></div>
      <p class="rationale">${esc(p.rationale)}</p>
      ${body}
      <p class="card-error" hidden></p>
      ${footer}
    </div>`;
}

function stepItem(s) {
  const c = s.content;
  if (s.kind === "start") return `<li class="step text"><span class="who">run</span> model <code>${esc(c.model)}</code> · ${when(s.created_at)}</li>`;
  if (s.kind === "text") return `<li class="step text"><span class="who">agent</span> ${esc(c.text)}</li>`;
  if (s.kind === "error") return `<li class="step err"><span class="who">error</span> ${esc(c.error)}</li>`;
  const label = s.kind === "tool_call" ? `→ ${esc(s.name)}` : `← ${esc(s.name)}`;
  return `<li class="step ${s.kind}"><details><summary><code>${label}</code></summary><pre>${esc(JSON.stringify(c, null, 2))}</pre></details></li>`;
}

async function triage(id) {
  busy = true;
  $("#run").disabled = true;
  $("#run").innerHTML = `<span class="spinner"></span> Agent working…`;
  $("#run-note").textContent = `Calling ${chosenModel} through the gateway; this takes a few turns.`;
  try {
    const res = await fetch(`/api/tickets/${id}/triage`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ model: chosenModel }),
    });
    const data = await res.json();
    if (data.ticket) render(data, data.error);
    else throw new Error(data.error || res.status);
  } catch (err) {
    $("#run-note").textContent = err.message;
    $("#run").disabled = false;
  } finally {
    busy = false;
    loadList();
  }
}

async function decide(id, decision, card) {
  const payload = {};
  const body = $('[name="body"]', card);
  const note = $('[name="note"]', card);
  const amount = $('[name="amount"]', card);
  if (body) payload.body = body.value;
  if (note) payload.note = note.value;
  if (amount) payload.amount_cents = Math.round(Number(amount.value) * 100);
  for (const b of card.querySelectorAll("button")) b.disabled = true;
  try {
    render(await api(`/api/proposals/${id}`, { method: "POST", body: JSON.stringify({ decision, payload }) }));
    loadList();
  } catch (err) {
    const e = $(".card-error", card);
    e.textContent = err.message;
    e.hidden = false;
    for (const b of card.querySelectorAll("button")) b.disabled = false;
  }
}

async function openNew() {
  const { customers } = await api("/api/customers");
  $("#customer-select").innerHTML = customers.map((c) => `<option value="${esc(c.id)}">${esc(c.name)} (${esc(c.plan)})</option>`).join("");
  $("#new-form").reset();
  $("#new-dialog").showModal();
}

async function createTicket(ev) {
  if (ev.submitter?.value !== "create") return;
  ev.preventDefault();
  const form = new FormData(ev.target);
  try {
    const d = await api("/api/tickets", { method: "POST", body: JSON.stringify(Object.fromEntries(form)) });
    $("#new-dialog").close();
    location.hash = String(d.ticket.id);
  } catch (err) {
    alert(err.message);
  }
}

boot();
