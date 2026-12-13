package mgmt

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestStoreImplementsAll (issue #906): the configured store implements
// every optional interface Mgmt asserts at run time, so no feature is
// silently off. On SQLite always, on Postgres under make test-pg.
func TestStoreImplementsAll(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		if missing := missingStoreCapabilities(s); len(missing) > 0 {
			t.Fatalf("%T lacks optional store capabilities: %v", s, missing)
		}
	})
	// A store that embeds the Store interface (not *SQLStore) forwards
	// Store's methods only and loses every capability. The check must say
	// so rather than treat the embedded interface as complete.
	var wrapped Store = struct{ Store }{}
	if got := missingStoreCapabilities(wrapped); len(got) != len(storeCapabilities) {
		t.Fatalf("struct{Store}: %d of %d capabilities reported missing: %v", len(got), len(storeCapabilities), got)
	}
	// One that embeds *SQLStore keeps them all (fakeClockStore,
	// storeclock_test.go, is such a wrapper).
	if got := missingStoreCapabilities(&fakeClockStore{SQLStore: &SQLStore{}}); len(got) != 0 {
		t.Fatalf("struct{*SQLStore}: missing %v", got)
	}
	if got := missingStoreCapabilities(nil); len(got) != len(storeCapabilities) {
		t.Fatalf("nil store: %v", got)
	}
}

// storeCapabilityExempt are package-level interfaces asserted on values
// other than the store, so they aren't capabilities.
var storeCapabilityExempt = map[string]bool{
	"ServiceAPI": true, // services.go: on the tailnet API client
	"Store":      true, // the required interface itself
}

// TestStoreCapabilitiesListed: every type assertion in package mgmt to
// an interface declared in the package is a capability listed in
// store_caps.go (or an exempt one above), nothing listed there is dead,
// and no anonymous interface is asserted on the store. It reads the
// source, so it also covers assertions the SQLite and Postgres runs
// never reach.
func TestStoreCapabilitiesListed(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File // package mgmt, non-test
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name.Name == "mgmt" {
			files = append(files, f)
		}
	}
	if len(files) < 50 {
		t.Fatalf("parsed only %d files of package mgmt in .", len(files))
	}
	listed := map[string]bool{}
	for _, c := range storeCapabilities {
		listed[c.name] = true
	}
	ifaces := map[string]bool{} // package-level interface types
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, sp := range gd.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok {
					if _, ok := ts.Type.(*ast.InterfaceType); ok {
						ifaces[ts.Name.Name] = true
					}
				}
			}
		}
	}
	asserted := map[string][]string{} // interface -> where
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok || ta.Type == nil { // x.(type) switches have no Type
				return true
			}
			pos := fset.Position(ta.Pos()).String()
			switch typ := ta.Type.(type) {
			case *ast.InterfaceType:
				if sel, ok := ta.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "store" {
					t.Errorf("%s: anonymous interface asserted on the store; name it and list it in store_caps.go", pos)
				}
			case *ast.Ident:
				if ifaces[typ.Name] && !storeCapabilityExempt[typ.Name] {
					asserted[typ.Name] = append(asserted[typ.Name], pos)
				}
			}
			return true
		})
	}
	var names []string
	for name := range asserted {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !listed[name] {
			t.Errorf("%s is asserted at %s but not listed in storeCapabilities (store_caps.go); add it there (both lists), or to storeCapabilityExempt if it isn't asserted on the store", name, strings.Join(asserted[name], ", "))
		}
	}
	for _, c := range storeCapabilities {
		if asserted[c.name] == nil {
			t.Errorf("store_caps.go lists %s, but nothing asserts it any more: remove it, or fold its methods into Store", c.name)
		}
	}
	if len(names) < 20 {
		t.Fatalf("found only %d asserted interfaces: is the scan still right? %v", len(names), names)
	}
}
