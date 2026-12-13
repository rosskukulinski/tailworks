package observability

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/mgmt"
	"gopkg.in/yaml.v3"
)

// rulesFile is a Prometheus rules file, the parts alerts.yaml uses.
type rulesFile struct {
	Groups []struct {
		Name  string `yaml:"name"`
		Rules []struct {
			Alert       string            `yaml:"alert"`
			Record      string            `yaml:"record"`
			Expr        string            `yaml:"expr"`
			For         string            `yaml:"for"`
			Labels      map[string]string `yaml:"labels"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

// exported returns the Prometheus names the mgmt and hostd registries
// export, walking their metric descriptions the way GET /metrics does
// (obs.PromName on each registered metric), plus `up`, the series
// Prometheus itself makes for a scrape target.
func exported(t *testing.T) map[string]bool {
	t.Helper()
	names := map[string]bool{"up": true}
	add := func(r *obs.Registry) {
		for _, md := range r.Snapshot(nil) {
			names[obs.PromName(md.Name, md.Unit, md.Kind)] = true
		}
	}
	add(mgmt.Metrics())
	// A Host that is prepared, not started: its registry is complete at New.
	h, err := hostd.New(hostd.Config{HostID: "h", Mgmt: &mgmtapi.Client{Base: "http://127.0.0.1:1"}, DataDir: t.TempDir(), WorkerdBin: "/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	add(h.Metrics())
	if len(names) < 30 {
		t.Fatalf("only %d metrics exported: did the registries change shape?", len(names))
	}
	return names
}

// alertRows returns the alert names docs/observability.md's "Alert rules"
// table has a row for (its first column).
func alertRows(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("../../docs/observability.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	re := regexp.MustCompile("^\\| `(Tailworks[A-Za-z]+)`")
	for _, line := range strings.Split(string(b), "\n") {
		if m := re.FindStringSubmatch(line); m != nil {
			rows[m[1]] = true
		}
	}
	return rows
}

// upRef matches a use of Prometheus's own `up` series (refs only knows
// tailworks' names).
var upRef = regexp.MustCompile(`(?:^|[^a-z_])up\s*[{=!<>]`)

// forRE is a Prometheus duration (1m, 30s, 1h30m).
var forRE = regexp.MustCompile(`^(\d+(?:ms|[smhdwy]))+$`)

// balanced reports whether expr's brackets pair up outside strings.
func balanced(expr string) bool {
	var stack []rune
	pairs := map[rune]rune{')': '(', ']': '[', '}': '{'}
	inString := false
	for i := 0; i < len(expr); i++ {
		c := rune(expr[i])
		switch {
		case inString:
			if c == '\\' {
				i++
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '(' || c == '[' || c == '{':
			stack = append(stack, c)
		case c == ')' || c == ']' || c == '}':
			if len(stack) == 0 || stack[len(stack)-1] != pairs[c] {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	return len(stack) == 0 && !inString
}

// TestAlertRules keeps alerts.yaml loadable and honest (issue #903). It
// parses as a Prometheus rules file; every rule is an alert with an
// expression, a severity and a summary, and a duration Prometheus accepts;
// every metric an expression reads is one the mgmt or hostd registry
// exports (a renamed metric fails here, not silently in Prometheus) and one
// docs/observability.md documents; and the "Alert rules" table there has
// one row per rule, no more and no fewer.
func TestAlertRules(t *testing.T) {
	b, err := os.ReadFile("alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var f rulesFile
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatalf("alerts.yaml: %v", err)
	}
	if len(f.Groups) == 0 {
		t.Fatal("alerts.yaml has no rule groups")
	}
	exp := exported(t)
	doc := documented(t)
	rows := alertRows(t)
	seen := map[string]bool{}
	for _, g := range f.Groups {
		if g.Name == "" {
			t.Error("a rule group has no name")
		}
		for i, r := range g.Rules {
			name := r.Alert
			if name == "" {
				t.Errorf("group %s, rule %d: no alert: (recording rules don't belong here: %q)", g.Name, i, r.Record)
				continue
			}
			if seen[name] {
				t.Errorf("%s: defined twice", name)
			}
			seen[name] = true
			if r.Expr == "" {
				t.Errorf("%s: no expr", name)
				continue
			}
			if !balanced(r.Expr) {
				t.Errorf("%s: unbalanced brackets or quotes in %q", name, r.Expr)
			}
			if r.For != "" && !forRE.MatchString(r.For) {
				t.Errorf("%s: for: %q is not a Prometheus duration", name, r.For)
			}
			switch r.Labels["severity"] {
			case "critical", "warning", "info":
			default:
				t.Errorf("%s: severity %q, want critical, warning or info", name, r.Labels["severity"])
			}
			if r.Annotations["summary"] == "" {
				t.Errorf("%s: no summary annotation", name)
			}
			used := refs([]string{r.Expr})
			if upRef.MatchString(r.Expr) {
				used = append(used, "up")
			}
			if len(used) == 0 {
				t.Errorf("%s reads no metric: %q", name, r.Expr)
			}
			for _, n := range used {
				if !exp[n] {
					t.Errorf("%s reads %s, which neither the mgmt nor the hostd registry exports", name, n)
				}
				if n != "up" && !doc[n] {
					t.Errorf("%s reads %s, which docs/observability.md doesn't list", name, n)
				}
			}
			if !rows[name] {
				t.Errorf("%s has no row in docs/observability.md's \"Alert rules\" table", name)
			}
		}
	}
	var extra []string
	for name := range rows {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		t.Errorf("docs/observability.md documents %s, which alerts.yaml doesn't define", name)
	}
	if len(seen) < 9 {
		t.Errorf("only %d alert rules; the platform events of #903 need more", len(seen))
	}
}
