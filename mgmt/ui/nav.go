package ui

import "strings"

// The sidebar (layout.html "sidenav"): the console's areas in groups, as
// most admin consoles lay them out. section says which item a path belongs
// to, so a detail page (/ui/hosts/h1) or a logs page keeps its area lit.

// navSection maps a UI path to its sidebar item ("" for none).
func navSection(path string) string {
	p := strings.TrimPrefix(path, "/ui/")
	switch {
	case p == "":
		return "overview"
	case strings.HasPrefix(p, "deployments"):
		return "deployments"
	case strings.HasPrefix(p, "objects"): // an object's logs too
		return "objects"
	case strings.HasPrefix(p, "hosts"):
		return "hosts"
	case strings.HasPrefix(p, "tenants/") && strings.Contains(p, "/workloads/"):
		return "deployments" // a workload's logs
	case strings.HasPrefix(p, "tenants"):
		return "tenants"
	case strings.HasPrefix(p, "approvals"):
		return "approvals"
	case strings.HasPrefix(p, "audit"):
		return "audit"
	}
	return ""
}

// crumb is one breadcrumb (layout.html "crumbs"); Href "" is this page.
type crumb struct{ Label, Href string }

// crumbs pairs its arguments as label, href, label, href, …; an odd last
// label is the current page.
func crumbs(kv ...string) []crumb {
	var out []crumb
	for i := 0; i < len(kv); i += 2 {
		c := crumb{Label: kv[i]}
		if i+1 < len(kv) {
			c.Href = kv[i+1]
		}
		out = append(out, c)
	}
	return out
}

// initial is the avatar letter for an actor ("ross@x" → "R").
func initial(actor string) string {
	for _, r := range actor {
		return strings.ToUpper(string(r))
	}
	return "?"
}
