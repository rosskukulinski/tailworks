package mgmt

import (
	"fmt"
	"slices"
	"sort"

	"github.com/rosskukulinski/tailworks/internal/features"
	"github.com/rosskukulinski/tailworks/internal/policy"
)

// Tailscale Services with tailnet.https (#749): the workload node serves
// its Service name on :443 too, TLS terminated by tailworks with the
// Service's certificate (netd/servicehttps.go). The Service definition
// lists tcp:443 next to tcp:80 then, and callers need a grant to both.

// ServicePorts are the ports a workload's Service definition lists:
// ServicePort, plus tcp:443 with tailnet.https.
func ServicePorts(https bool) []string { return CallerPorts(https) }

// serviceDefPorts are the ports an adopted definition should list:
// tailworks owns tcp:80 and tcp:443 (each listed exactly when served), and
// keeps any other port an admin put there.
func serviceDefPorts(have []string, https bool) []string {
	other := slices.DeleteFunc(slices.Clone(have), func(p string) bool { return p == ServicePort || p == CallerHTTPSPort })
	return append(ServicePorts(https), other...)
}

// sameServicePorts reports whether a definition's ports are exactly want
// (in any order).
func sameServicePorts(have, want []string) bool {
	a, b := slices.Clone(have), slices.Clone(want)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// serviceHTTPSWarnings: with tailnet.https, a caller whose grant to the
// Service covers tcp:80 but no grant covers tcp:443 can't reach the
// https:// Service name. One warning per such src, with the grant to add.
// Never fails the preflight (the caller grants are the admin's).
func serviceHTTPSWarnings(pol *Policy, service string, https bool) []string {
	if pol == nil || service == "" || !https {
		return nil
	}
	var srcs []string
	for _, g := range pol.Grants {
		if len(g.IP) == 0 || !slices.Contains(g.Dst, service) {
			continue
		}
		on80 := slices.ContainsFunc(g.IP, func(e string) bool { return ipCoversTCP(e, 80) })
		for _, src := range g.Src {
			if on80 && !slices.Contains(srcs, src) && !pol.HasIPGrantPort(src, service, CallerHTTPSPort) {
				srcs = append(srcs, src)
			}
		}
	}
	sort.Strings(srcs)
	var out []string
	for _, src := range srcs {
		g := policy.EntryHuJSON(map[string]any{"src": []string{src}, "dst": []string{service}, "ip": []string{CallerHTTPSPort}})
		out = append(out, fmt.Sprintf("%s may call %s on %s but not on %s, so https:// on the Service name won't answer it (tailnet.https); add to \"grants\": %s",
			src, service, CallerPort, CallerHTTPSPort, g))
	}
	return out
}

// serviceHTTPSFeatures adds features.ServiceHTTPS to a placement's needed
// features when the workload has a Service and tailnet.https: an older
// host would advertise the Service on :80 only. Not in
// features.Required: whether the workload has a Service is mgmt's
// decision (tailnet.service, teams), not the bundle's alone.
func serviceHTTPSFeatures(need []string, service string, cfg *TwConfig) []string {
	if service == "" || cfg == nil || !cfg.Tailnet.HTTPS || slices.Contains(need, features.ServiceHTTPS) {
		return need
	}
	out := append(slices.Clone(need), features.ServiceHTTPS)
	slices.Sort(out)
	return out
}
