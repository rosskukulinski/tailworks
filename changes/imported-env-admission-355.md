---
kind: fix
upgrade: []
---
A Worker that reaches its Durable Objects through
`import { env } from "cloudflare:workers"` (as the Agents SDK examples
`cross-domain` and `mcp-elicitation` do) can now create a new object of a
class listed in `tailnet.objects`, instead of getting
`403 create_not_admitted`. The imported `env` admits with the create ticket
of the request (or cron run, queue batch or service binding call) being
handled, read at the call, and only until its handler returns. At module
init, in an alarm, on a public or ticket-less request, or from a timer
still running after the handler returned, it still creates nothing
(docs/create-admission.md, "The imported env").
