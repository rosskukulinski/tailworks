package mgmtapi_test

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// clientOpsSuffixes are what oapi-codegen appends to an operationId in the
// names it generates (methods, params, bodies, responses). "" is the bare
// method name.
var clientOpsSuffixes = []string{
	"",
	"JSONBody",
	"JSONRequestBody",
	"Params",
	"Response",
	"WithBody",
	"WithBodyWithResponse",
	"WithResponse",
}

// TestClientOperationsDrift keeps include-operation-ids in
// api/oapi-codegen.client.yaml equal to the operations hostd/mgmtapi and
// hostd/upgrade.go reference (#518). A missing entry already fails
// `go build` with "undefined"; this test catches the other direction, an
// entry no code uses any more, so the list doesn't rot.
func TestClientOperationsDrift(t *testing.T) {
	specOps := clientOpsSpecIDs(t, "../../api/openapi.yaml")
	include := clientOpsIncludeList(t, "../../api/oapi-codegen.client.yaml")
	if len(include) == 0 {
		t.Fatal("api/oapi-codegen.client.yaml: no include-operation-ids entries found")
	}
	if !slices.IsSorted(include) {
		t.Errorf("include-operation-ids is not sorted: %v", include)
	}
	for _, op := range include {
		if !specOps[op] {
			t.Errorf("include-operation-ids lists %s, which is not an operationId in api/openapi.yaml", op)
		}
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(f string) bool { return strings.HasSuffix(f, "_test.go") })
	files = append(files, "../upgrade.go")
	used := map[string]bool{}
	for _, f := range files {
		for _, name := range clientOpsReferencedNames(t, f) {
			if op := clientOpsMatch(name, specOps); op != "" {
				used[op] = true
			}
		}
	}
	if len(used) == 0 {
		t.Fatal("found no generated-client references in hostd/mgmtapi or hostd/upgrade.go; the scanner is broken")
	}
	for op := range used {
		if !slices.Contains(include, op) {
			t.Errorf("hostd references %s, which is missing from include-operation-ids in api/oapi-codegen.client.yaml", op)
		}
	}
	for _, op := range include {
		if !used[op] {
			t.Errorf("include-operation-ids lists %s, but nothing in hostd/mgmtapi or hostd/upgrade.go calls it; remove it and run make api", op)
		}
	}
}

// clientOpsReferencedNames returns the names selected from the generated
// client in a Go file: X in `v1.X` and in `<expr>.V1().X`.
func clientOpsReferencedNames(t *testing.T, path string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch x := sel.X.(type) {
		case *ast.Ident:
			if x.Name == "v1" {
				names = append(names, sel.Sel.Name)
			}
		case *ast.CallExpr:
			if fn, ok := x.Fun.(*ast.SelectorExpr); ok && fn.Sel.Name == "V1" {
				names = append(names, sel.Sel.Name)
			}
		}
		return true
	})
	return names
}

// clientOpsMatch maps a generated name to its operationId, or "" when the
// name is a schema type rather than an operation's.
func clientOpsMatch(name string, ops map[string]bool) string {
	best := ""
	for _, s := range clientOpsSuffixes {
		op, ok := strings.CutSuffix(name, s)
		if ok && ops[op] && len(op) > len(best) {
			best = op
		}
	}
	return best
}

// clientOpsSpecIDs returns every operationId in the spec.
func clientOpsSpecIDs(t *testing.T, path string) map[string]bool {
	t.Helper()
	ops := map[string]bool{}
	for _, line := range clientOpsLines(t, path) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "operationId:"); ok {
			ops[strings.TrimSpace(v)] = true
		}
	}
	if len(ops) == 0 {
		t.Fatalf("%s: no operationIds found", path)
	}
	return ops
}

// clientOpsIncludeList returns the `- X` items under include-operation-ids.
func clientOpsIncludeList(t *testing.T, path string) []string {
	t.Helper()
	var ids []string
	in := false
	for _, line := range clientOpsLines(t, path) {
		trim := strings.TrimSpace(line)
		switch {
		case trim == "include-operation-ids:":
			in = true
		case in && strings.HasPrefix(trim, "#"):
		case in && strings.HasPrefix(trim, "- "):
			ids = append(ids, strings.TrimSpace(strings.TrimPrefix(trim, "- ")))
		case in:
			in = false
		}
	}
	return ids
}

func clientOpsLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}
