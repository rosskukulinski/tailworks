package mgmt

// A Tailscale Service by default (#750): Services stay opt-in
// (tailworks.jsonc tailnet.service), except for a workload with
// "replicas" > 1, which gets svc:<workload> when tailnet.service is
// absent. A Service is how several replicas share one name and address.
// An explicit false opts out. The rule lives here so tw deploy, tw policy
// (both through mgmt's preflight) and the deploy itself agree.
//
// Headscale has no Services: there the default doesn't apply and the
// replicas are reached at their own workload nodes, as before; only an
// explicit tailnet.service is refused (profile_unsupported).

// ServiceDefaulted reports whether the workload gets a Service only because
// of the default: tailnet.service is absent (or null) and replicas > 1.
func (c *TwConfig) ServiceDefaulted() bool {
	if c == nil || c.Replicas <= 1 {
		return false
	}
	raw := c.Tailnet.Service
	return len(raw) == 0 || string(raw) == "null"
}

// serviceDefaultSkipped reports whether the default would apply on a tenant
// that can't have Services (Headscale), so the deploy goes without one.
func serviceDefaultSkipped(t Tenant, cfg *TwConfig) bool {
	return t.Headscale() && cfg.ServiceDefaulted()
}

// ServiceDefaultOptOut is the fix line a deploy that fails on a defaulted
// Service adds: the way to deploy the replicas without one.
const ServiceDefaultOptOut = `or deploy without a Service: set "tailnet": { "service": false } in tailworks.jsonc (replicas > 1 get svc:<workload> by default)`

// serviceDefaultFix appends ServiceDefaultOptOut to a deploy error caused by
// a defaulted Service (missing Services scope).
func serviceDefaultFix(cfg *TwConfig, err error) error {
	if e, ok := err.(*Error); ok && cfg.ServiceDefaulted() {
		e.Message += "; " + ServiceDefaultOptOut
	}
	return err
}
