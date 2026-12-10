---
kind: feature
upgrade: []
---
A new template, `tw init <dir> --template triage-desk`: a support inbox
where an LLM agent triages tickets with tools and only proposes replies,
refunds and escalations, and a person on the tailnet approves, edits or
rejects each one. Decisions are recorded by tailnet identity, tagged nodes
can file tickets but not decide, and refund limits are checked in code.
Tickets, the agent's trace and the proposals live in D1 (the first template
that uses it), with migrations for the schema and demo data. The model is
an LLM gateway on the tailnet that speaks the Anthropic Messages API, such
as Aperture, when `vars.LLM_URL` is set; otherwise a scripted mock, so it
runs under `tw dev` and in its tests with no gateway.
