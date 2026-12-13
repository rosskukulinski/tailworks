// Package observability holds the tailnet-only OpenTelemetry stack in this
// directory (README.md). Its test keeps the dashboards and alert rules in
// step with the metrics tailworks documents.
package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// metricRef matches a tailworks metric in a PromQL expression.
var metricRef = regexp.MustCompile(`\b(?:tw|http)_[a-z_]+\b`)

// documented returns the Prometheus names in docs/observability.md's
// metric tables (the second column).
func documented(t *testing.T) map[string]bool {
	b, err := os.ReadFile("../../docs/observability.md")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		cols := strings.Split(line, "|")
		if len(cols) < 4 {
			continue
		}
		if m := regexp.MustCompile("^\\s*`([a-z_]+)`\\s*$").FindStringSubmatch(cols[2]); m != nil {
			names[m[1]] = true
		}
	}
	if len(names) < 20 {
		t.Fatalf("found only %d metric names in docs/observability.md: did its tables change shape?", len(names))
	}
	return names
}

// notMetric matches what in PromQL names a label, not a metric: quoted
// strings, matchers, by/without lists and label_values' label argument.
var notMetric = []*regexp.Regexp{
	regexp.MustCompile(`"(?:[^"\\]|\\.)*"`),
	regexp.MustCompile(`\b[a-z_]+\s*(?:=~|!~|!=|=)`),
	regexp.MustCompile(`\b(?:by|without)\s*\([^)]*\)`),
	regexp.MustCompile(`,\s*[a-z_]+\s*\)\s*$`),
}

// refs returns the tailworks metrics the expressions use.
func refs(exprs []string) []string {
	set := map[string]bool{}
	for _, e := range exprs {
		for _, re := range notMetric {
			e = re.ReplaceAllString(e, " ")
		}
		for _, m := range metricRef.FindAllString(e, -1) {
			// A histogram's series are the documented name plus a suffix.
			for _, suf := range []string{"_bucket", "_count", "_sum"} {
				m = strings.TrimSuffix(m, suf)
			}
			set[m] = true
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// promExprs collects every "expr", "query" and "definition" string in a
// JSON document, except Loki's and Tempo's queries (their field names
// aren't metrics).
func promExprs(v any, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		if ds, ok := x["datasource"].(map[string]any); ok {
			if t, _ := ds["type"].(string); t == "loki" || t == "tempo" {
				return
			}
		}
		for k, c := range x {
			if s, ok := c.(string); ok && (k == "expr" || k == "query" || k == "definition") {
				*out = append(*out, s)
			}
			promExprs(c, out)
		}
	case []any:
		for _, c := range x {
			promExprs(c, out)
		}
	}
}

func TestDashboardsUseDocumentedMetrics(t *testing.T) {
	doc := documented(t)
	files, _ := filepath.Glob("grafana/dashboards/*.json")
	if len(files) == 0 {
		t.Fatal("no dashboards")
	}
	uids := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		uid, _ := d["uid"].(string)
		if uid == "" || uids[uid] != "" {
			t.Errorf("%s: uid %q is empty or also in %s", f, uid, uids[uid])
		}
		uids[uid] = f
		var exprs []string
		promExprs(d, &exprs)
		used := refs(exprs)
		if len(used) == 0 {
			t.Errorf("%s uses no tailworks metric", f)
		}
		for _, n := range used {
			if !doc[n] {
				t.Errorf("%s uses %s, which docs/observability.md doesn't list", f, n)
			}
		}
	}
}

func TestAlertsUseDocumentedMetrics(t *testing.T) {
	doc := documented(t)
	b, err := os.ReadFile("alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var exprs []string
	for _, line := range strings.Split(string(b), "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "expr:") {
			exprs = append(exprs, s)
		}
	}
	if len(exprs) == 0 {
		t.Fatal("no alert expressions")
	}
	for _, n := range refs(exprs) {
		if !doc[n] {
			t.Errorf("alerts.yaml uses %s, which docs/observability.md doesn't list", n)
		}
	}
}
