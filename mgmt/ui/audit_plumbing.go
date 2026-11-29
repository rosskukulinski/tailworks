package ui

import (
	"net/url"

	"github.com/rosskukulinski/tailworks/internal/auditfmt"
)

// auditPlumbing is the audit page's plumbing filter (#406): without an
// event filter or ?all=1, the page hides the kinds `tw audit` hides
// (auditfmt.Plumbing) and links to the page with them.
type auditPlumbing struct {
	ShowAll      bool   // ?all=1: every kind
	Hidden       string // "N plumbing records hidden (…)" on this page; "" when none
	ShowAllURL   string // this page with ?all=1
	HidePlumbURL string // with ShowAll: the page without it
}

// hidePlumbing filters recs unless kind is set or showAll; filters are the
// page's query (without the cursor), for the show/hide links.
func hidePlumbing(recs []auditRecord, kind string, showAll bool, filters url.Values) ([]auditRecord, auditPlumbing) {
	p := auditPlumbing{ShowAll: showAll}
	with := url.Values{}
	for k, v := range filters {
		with[k] = v
	}
	without := url.Values{}
	for k, v := range filters {
		without[k] = v
	}
	with.Set("all", "1")
	without.Del("all")
	p.ShowAllURL, p.HidePlumbURL = "/ui/audit?"+with.Encode(), "/ui/audit?"+without.Encode()
	if kind != "" || showAll {
		return recs, p
	}
	counts := map[string]int{}
	out := recs[:0:0]
	for _, r := range recs {
		if auditfmt.Plumbing(r.Kind) {
			counts[r.Kind]++
			continue
		}
		out = append(out, r)
	}
	p.Hidden = auditfmt.HiddenSummary(counts)
	return out, p
}
