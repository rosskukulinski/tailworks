---
kind: fix
upgrade: []
---
Public routes: a deployment that hasn't gone active, or that failed or was
refused, no longer changes the public ingress of the deployment that is
serving (issue #1143). hostd reconciled a workload's public node from the
assigned deployment on every assignment sync, whether or not that
deployment was the one serving. A sync that ran while a deployment with
public routes was still starting could start a public node for it, even if
the deploy was then refused (`https_required`) and the older deployment,
without public routes, kept serving. And a failed deployment without public
routes closed the serving deployment's public listener. Now only the
deployment a host is serving applies its public routes; a new deployment
applies them when it goes active, as before.
