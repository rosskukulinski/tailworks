package mgmt

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	repodocs "github.com/rosskukulinski/tailworks/docs"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// errfLiteralCode is a literal code mgmt answers with:
// errf(<status>, "<code>", …). A code passed on from a host's answer
// (approvals.go's hostError, d1.go) is not a literal and is not matched.
var errfLiteralCode = regexp.MustCompile(`\berrf\(\s*[^,"]+,\s*"([a-z0-9_]+)"`)

// errorCodeTableRow is a row of the table in ErrorCode's description.
var errorCodeTableRow = regexp.MustCompile("(?m)^\\| `([a-z0-9_]+)` \\|")

// errorsCatalogEntry is a code's heading in docs/errors.md.
var errorsCatalogEntry = regexp.MustCompile(`(?m)^### ([a-z0-9_]+)$`)

// errorCodesOutsideV1 are the codes mgmt answers only outside the /v1
// contract, so ErrorCode does not list them, by the one file that answers
// each. They still need their docs/errors.md entry.
var errorCodesOutsideV1 = map[string]string{
	// The MCP server's undeploy tool: a JSON-RPC tool result, not a /v1
	// Error body (/mcp is outside the generated contract: exclude-tags).
	"already_stopped": "mcp.go",
}

// TestErrorCodesInSpecAndCatalog: every code mgmt answers (errf) is in the
// spec's ErrorCode enum, so a client that switches on the code never meets
// a value the spec rules out, and every code has its docs/errors.md entry,
// where each error's doc_url points. The suites' response validation
// (specReporter) only sees the errors the tests provoke: CreateRollback
// answered no_rollback_target and bundle_pruned, which ErrorCode lacked,
// and a stale specGaps entry hid it (#1088). ErrorCode's description table
// and its enum list the same codes.
func TestErrorCodesInSpecAndCatalog(t *testing.T) {
	doc, err := v1.Spec()
	if err != nil {
		t.Fatal(err)
	}
	sr := doc.Components.Schemas["ErrorCode"]
	if sr == nil || sr.Value == nil {
		t.Fatal("api/openapi.yaml has no ErrorCode schema")
	}
	enum := map[string]bool{}
	for _, v := range sr.Value.Enum {
		s, _ := v.(string)
		enum[s] = true
	}
	table := map[string]bool{}
	for _, m := range errorCodeTableRow.FindAllStringSubmatch(sr.Value.Description, -1) {
		table[m[1]] = true
	}
	for _, c := range slices.Sorted(maps.Keys(enum)) {
		if !table[c] {
			t.Errorf("ErrorCode's enum has %s, its description table doesn't: add a row in api/openapi.yaml, then make api", c)
		}
	}
	for _, c := range slices.Sorted(maps.Keys(table)) {
		if !enum[c] {
			t.Errorf("ErrorCode's description table has %s, its enum doesn't: add it in api/openapi.yaml, then make api", c)
		}
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	where := map[string][]string{} // code → the files that answer it
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range errfLiteralCode.FindAllStringSubmatch(string(b), -1) {
			if !slices.Contains(where[m[1]], f) {
				where[m[1]] = append(where[m[1]], f)
			}
		}
	}
	if len(where) < 90 {
		t.Fatalf("found only %d errf(…, \"<code>\", …) codes in mgmt: is the pattern stale?", len(where))
	}
	for _, c := range slices.Sorted(maps.Keys(where)) {
		if !enum[c] && !slices.Equal(where[c], []string{errorCodesOutsideV1[c]}) {
			t.Errorf("%s answers %s, which ErrorCode lacks: add it to its enum and description table in api/openapi.yaml (one per line), then make api",
				strings.Join(where[c], ", "), c)
		}
	}
	for c, f := range errorCodesOutsideV1 {
		if enum[c] || !slices.Contains(where[c], f) {
			t.Errorf("errorCodesOutsideV1[%q] is stale: ErrorCode lists it, or %s no longer answers it", c, f)
		}
	}

	md, ok := repodocs.Read("errors.md")
	if !ok {
		t.Fatal("docs/errors.md is not embedded")
	}
	documented := map[string]bool{}
	for _, m := range errorsCatalogEntry.FindAllStringSubmatch(md, -1) {
		documented[m[1]] = true
	}
	codes := maps.Clone(enum)
	for c := range where {
		codes[c] = true
	}
	for _, c := range slices.Sorted(maps.Keys(codes)) {
		if documented[c] {
			continue
		}
		why := "ErrorCode lists it"
		if fs := where[c]; fs != nil {
			why = strings.Join(fs, ", ") + " answers it"
		}
		t.Errorf("docs/errors.md has no `### %s` entry (When/Fix); %s", c, why)
	}
}
