---
kind: fix
upgrade: []
---
A deploy of an app with tailworks.jsonc `"public"` routes now fails with
`https_required` when the tailnet issues no HTTPS certificates: HTTPS
Certificates or MagicDNS is off (issue #1119, ADR-029 D6 step 3). Before,
the deploy went through, but Funnel serves HTTPS only, so its routes never
answered. The refusal comes before the new deployment replaces the active
one, which keeps serving, and `tw deploy` shows it as the detail of
`deploy_failed`. To fix it, turn on MagicDNS and HTTPS Certificates in the
admin console (DNS page) and deploy again. A public deploy now also waits
for its workload's tailnet node to join before it goes live, as a
`tailnet.https` deploy already does.

Operator action: none. A public app whose routes never answered because
the tailnet had no HTTPS certificates gets `https_required` on its next
deploy.
