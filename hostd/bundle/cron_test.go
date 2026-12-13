package bundle

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func cronFiles(wrangler string) map[string][]byte {
	return map[string][]byte{
		"wrangler.jsonc":  []byte(wrangler),
		"tailworks.jsonc": []byte(`{"tailnet":{"tags":["tag:x"]}}`),
		"src/index.js":    []byte(`export default { scheduled() {} }`),
	}
}

func TestParseCrons(t *testing.T) {
	a, err := Parse(cronFiles(`{
		"name": "c", "main": "src/index.js",
		// JSONC comments and trailing commas, as wrangler allows
		"triggers": { "crons": ["*/5 * * * *", "0 18 * * friL",], },
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(a.Crons, "|") != "*/5 * * * *|0 18 * * friL" {
		t.Fatalf("crons = %q", a.Crons)
	}
	a, err = Parse(cronFiles(`{"name":"c","main":"src/index.js"}`))
	if err != nil || len(a.Crons) != 0 {
		t.Fatalf("no triggers: %v %q", err, a.Crons)
	}
	a, err = Parse(cronFiles(`{"name":"c","main":"src/index.js","triggers":{"crons":[]}}`))
	if err != nil || len(a.Crons) != 0 {
		t.Fatalf("empty triggers (wrangler's way to remove them): %v %q", err, a.Crons)
	}
}

func TestParseCronsInvalid(t *testing.T) {
	many := `"* * * * *"` + strings.Repeat(`,"* * * * *"`, 10)
	for cfg, want := range map[string]string{
		`{"triggers":{"crons":["* * * *"]}}`:               "want 5 fields",
		`{"triggers":{"crons":["* * * * 0"]}}`:             "1 = Sunday",
		`{"triggers":{"crons":["0 0 30 2 *"]}}`:            "never fires",
		`{"triggers":{"crons":["* * * * *","* * * * *"]}}`: "twice",
		`{"triggers":{"crons":[` + many + `]}}`:            "at most",
		`{"triggers":{"crons":"* * * * *"}}`:               "cannot unmarshal",
		`{"triggers":{"crons":[5]}}`:                       "cannot unmarshal",
	} {
		_, err := Parse(cronFiles(`{"name":"c","main":"src/index.js",` + strings.TrimPrefix(cfg, "{")))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want error containing %q, got %v", cfg, want, err)
		}
	}
}

func TestParseCronsNodeRuntime(t *testing.T) {
	files := map[string][]byte{
		"tailworks.jsonc": []byte(`{"runtime":"node","main":"dist/server.mjs","tailnet":{"tags":["tag:x"]}}`),
		"wrangler.jsonc":  []byte(`{"triggers":{"crons":["* * * * *"]}}`),
		"dist/server.mjs": []byte(`1`),
	}
	if _, err := Parse(files); err == nil || !strings.Contains(err.Error(), "node.crons") {
		t.Fatalf("node + wrangler crons: %v", err)
	}
	files["wrangler.jsonc"] = []byte(`{"name":"n"}`)
	if _, err := Parse(files); err != nil {
		t.Fatalf("node without crons: %v", err)
	}
}

// TestParseNodeCrons (#973): node.crons are path crons with the workerd
// runtime's limits.
func TestParseNodeCrons(t *testing.T) {
	parse := func(crons string) (*App, error) {
		return Parse(map[string][]byte{
			"tailworks.jsonc": []byte(`{"runtime":"node","main":"s.mjs","node":{"crons":` + crons + `}}`),
			"s.mjs":           []byte(`1`),
		})
	}
	a, err := parse(`[{"path":"/api/cron","schedule":"0 3 * * *"},{"path":"/api/cron?job=b","schedule":"*/5 * * * *"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Crons, []string{"0 3 * * *", "*/5 * * * *"}) || a.Node.CronPaths["*/5 * * * *"] != "/api/cron?job=b" {
		t.Fatalf("crons %q paths %v", a.Crons, a.Node.CronPaths)
	}
	if a, err := parse(`[]`); err != nil || len(a.Crons) != 0 {
		t.Fatalf("empty: %v %v", a, err)
	}
	many := "["
	for i := range 11 {
		if i > 0 {
			many += ","
		}
		many += fmt.Sprintf(`{"path":"/c","schedule":"%d * * * *"}`, i)
	}
	many += "]"
	for crons, want := range map[string]string{
		`[{"path":"/c","schedule":"0 0 * * 0"}]`:                                      "schedule",
		`[{"path":"/c","schedule":"0 0 30 2 *"}]`:                                     "schedule",
		`[{"path":"","schedule":"* * * * *"}]`:                                        "missing",
		`[{"path":"api/cron","schedule":"* * * * *"}]`:                                "absolute path",
		`[{"path":"//evil.example/x","schedule":"* * * * *"}]`:                        "absolute path",
		`[{"path":"http://x/c","schedule":"* * * * *"}]`:                              "absolute path",
		`[{"path":"/a b","schedule":"* * * * *"}]`:                                    "spaces",
		`[{"path":"/a#b","schedule":"* * * * *"}]`:                                    "'#'",
		`[{"path":"/a","schedule":"* * * * *"},{"path":"/b","schedule":"* * * * *"}]`: "already used",
		many: "at most 10",
	} {
		if _, err := parse(crons); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want error containing %q, got %v", crons, want, err)
		}
	}
}
