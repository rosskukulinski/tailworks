package gen_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// TestCapnpQuoteWorkerd: the pinned workerd reads back exactly the values
// hostd quotes into config.capnp, for the strings FuzzCapnpQuote starts
// from (gen.CapnpQuoteSeeds), as var bindings the tenant Worker returns.
// FuzzCapnpQuote checks the quoting against a tokenizer written from the
// capnp grammar; this test is what ties that tokenizer to the real parser,
// so the fuzz target can stay free of workerd. Skips without workerd
// (TW_WORKERD or node_modules/.bin/workerd, as every workerd test here).
func TestCapnpQuoteWorkerd(t *testing.T) {
	want := map[string]any{}
	var vars []string
	for i, s := range gen.CapnpQuoteSeeds {
		if !utf8.ValidString(s) {
			continue // JSON cannot carry it; FuzzCapnpQuote covers the bytes
		}
		name := fmt.Sprintf("V%d", i)
		want[name] = s
		vars = append(vars, jsonStr(name)+": "+jsonStr(s))
	}
	// A pretty-printed object: raw newlines in the JSON text hostd quotes.
	want["OBJ"] = map[string]any{"k": `a "quoted" \ value`, "n": float64(1)}
	vars = append(vars, "\"OBJ\": {\n    \"k\": "+jsonStr(`a "quoted" \ value`)+",\n    \"n\": 1\n  }")
	wr := `{"name": "w", "main": "index.js", "compatibility_date": "2026-04-01", "vars": {` + strings.Join(vars, ",\n  ") + `}}`
	js := `export default { fetch(req, env) {
  const out = {};
  for (const k of Object.keys(env)) if (/^(V\d+|OBJ)$/.test(k)) out[k] = env[k];
  return Response.json(out);
} }`
	in := startFiles(t, map[string][]byte{"index.js": []byte(js), "wrangler.jsonc": []byte(wr)})
	code, _, got := in.get("/", wl)
	if code != 200 {
		t.Fatalf("%d %v", code, got)
	}
	if len(got) != len(want) {
		t.Errorf("workerd exposed %d vars, the config has %d: %v", len(got), len(want), got)
	}
	for name, w := range want {
		if g := got[name]; !reflect.DeepEqual(g, w) {
			t.Errorf("%s: workerd read %q (%T), hostd quoted %q", name, g, g, w)
		}
	}
}
