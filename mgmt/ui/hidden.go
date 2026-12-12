package ui

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Stopped deployments and dead objects are hidden by default (#839), as in
// `tw ls`: the overview, the tenant page and /ui/objects list the
// deployments that aren't stopped and the objects whose status is live.
// ?all=1 lists them all, and each section links to the other view. A
// record's own page still renders whatever its status.

// LiveStatuses are the object statuses listed by default: mgmt.LiveStatuses,
// copied because this package can't import mgmt (TestUILiveStatuses in mgmt
// checks the copy).
var LiveStatuses = []string{"pending", "minted", "assigned", "ready"}

// hideToggle is one section's show/hide state and links.
type hideToggle struct {
	ShowAll bool   // ?all=1
	Hidden  string // "2 stopped hidden"; "" when nothing is
	ShowURL string // this page with ?all=1
	HideURL string // this page without it
}

// newHideToggle reads ?all= from r and builds the links to the page with
// and without it, back at #anchor. A page number is dropped: the other
// view has other pages.
func newHideToggle(r *http.Request, anchor string) hideToggle {
	q := r.URL.Query()
	t := hideToggle{ShowAll: q.Get("all") == "1"}
	q.Del("page")
	q.Del("ok")
	q.Del("err")
	link := func(all bool) string {
		v := url.Values{}
		for k, vs := range q {
			v[k] = vs
		}
		if all {
			v.Set("all", "1")
		} else {
			v.Del("all")
		}
		s := r.URL.Path
		if len(v) > 0 {
			s += "?" + v.Encode()
		}
		if anchor != "" {
			s += "#" + anchor
		}
		return s
	}
	t.ShowURL, t.HideURL = link(true), link(false)
	return t
}

// hideStoppedDeployments drops the stopped deployments unless t.ShowAll,
// and says how many it dropped.
func hideStoppedDeployments(deps []deployment, t hideToggle) ([]deployment, hideToggle) {
	if t.ShowAll {
		return deps, t
	}
	n := 0
	out := slices.DeleteFunc(slices.Clone(deps), func(d deployment) bool {
		if d.Status == "stopped" {
			n++
			return true
		}
		return false
	})
	if n > 0 {
		t.Hidden = fmt.Sprintf("%d stopped hidden", n)
	}
	return out, t
}

// hideDeadObjects drops the objects whose status isn't live unless
// t.ShowAll, and says how many of each status it dropped.
func hideDeadObjects(objs []object, t hideToggle) ([]object, hideToggle) {
	if t.ShowAll {
		return objs, t
	}
	counts := map[string]int{}
	out := slices.DeleteFunc(slices.Clone(objs), func(o object) bool {
		if slices.Contains(LiveStatuses, o.Status) {
			return false
		}
		counts[o.Status]++
		return true
	})
	t.Hidden = hiddenSummary(counts)
	return out, t
}

// hiddenSummary is "1 failed, 3 killed hidden", statuses sorted; "" for none.
func hiddenSummary(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	var parts []string
	for _, st := range slices.Sorted(maps.Keys(counts)) {
		name := st
		if name == "" {
			name = "unknown"
		}
		parts = append(parts, fmt.Sprintf("%d %s", counts[st], name))
	}
	return strings.Join(parts, ", ") + " hidden"
}
