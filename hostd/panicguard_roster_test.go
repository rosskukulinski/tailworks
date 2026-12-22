package hostd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestPanicGuardRoster (issue #896) keeps the set of goroutine roots that
// recover a panic explicit. A panic in a goroutine that owns shared Host
// state must still crash the process (panicguard.go says why), so a guard
// is added or removed here on purpose, with the review that the root holds
// no shared lock, not by accident in a copy of a nearby goroutine.
//
// The roster lists, per non-test hostd source file, the functions whose
// `go` statements are guarded (the goroutine's body defers recoverPanic
// first, after an optional WaitGroup Done or channel close, or the launch
// is a guard call) and the request handler constructors that wrap their
// handler in guardHandler. Every other `go` statement and handler in the
// package is unguarded, and that is what the test checks: a new guarded
// root, or a lost one, changes the roster and fails here.
//
// A test that panics at an unguarded root is not possible without crashing
// the test binary; this roster is the check that those roots have no guard.
func TestPanicGuardRoster(t *testing.T) {
	t.Parallel()
	wantGo := map[string][]string{ // file → enclosing functions with a guarded go statement, sorted
		"connect.go":    {"serveConnect"},
		"containers.go": {"serveExec", "serveExec"}, // the stdout and stderr pumps
		"cron.go":       {"cronLoop"},
		"node.go":       {"onNodeExit", "spawnNode"},
		"paths.go":      {"probeTenant"},
		"queuelease.go": {"keepLeases"}, // a batch's lease extension, from claim to settle
		"queues.go":     {"queueLoop"},
		"restart.go":    {"onExit", "onExit"}, // the restart and the recovery watcher
		"telemetry.go":  {"export", "refresh"},
		"workload.go":   {"bootVM", "spawn"},

		// The degrade watcher: it holds inst.mu only to read, never across a call.
		"workerdcluster.go": {"startDegradeWatch"},
	}
	wantHandlers := map[string][]string{ // file → handler constructors that call guardHandler, sorted
		"http.go": {"egressObjHandler", "egressWLHandler", "hostAPI", "ingressHandler"},
		"node.go": {"nodeEgress"},
	}
	// Roots that must never recover: a guard on one of these is a bug even
	// if someone also updates wantGo (they update maps under h.mu, or are
	// the host's own loops). Not exhaustive; the ones the audit named.
	neverGuarded := map[string][]string{
		"heartbeat.go":  {"heartbeat"},
		"host.go":       {"Start", "Close", "syncAssignments"},
		"objects.go":    {"create", "startNodeLocked", "awaitNode"},
		"poolnodes.go":  {"noteDemand", "maintainPools"},
		"egressgate.go": {"holdEgress", "rereport"},
	}

	gotGo := map[string][]string{}
	gotHandlers := map[string][]string{}
	funcs := map[string]map[string]bool{} // file → function names, for the neverGuarded spelling check
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if funcs[f] == nil {
				funcs[f] = map[string]bool{}
			}
			funcs[f][fn.Name.Name] = true
			if callsGuardHandler(fn.Body) {
				gotHandlers[f] = append(gotHandlers[f], fn.Name.Name)
			}
			locals := localClosures(fn.Body)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				g, ok := n.(*ast.GoStmt)
				if !ok {
					return true
				}
				if goStmtGuarded(g, locals) {
					gotGo[f] = append(gotGo[f], fn.Name.Name)
				}
				return true
			})
		}
	}
	for _, m := range []map[string][]string{gotGo, gotHandlers} {
		for _, v := range m {
			sort.Strings(v)
		}
	}
	diff := func(what string, want, got map[string][]string) {
		files := map[string]bool{}
		for f := range want {
			files[f] = true
		}
		for f := range got {
			files[f] = true
		}
		for f := range files {
			if !slices.Equal(want[f], got[f]) {
				t.Errorf("%s in %s: guarded in %v, roster says %v (update the roster only after checking the root holds no shared lock: panicguard.go)", what, f, got[f], want[f])
			}
		}
	}
	diff("go statements", wantGo, gotGo)
	diff("handler constructors", wantHandlers, gotHandlers)
	for f, fns := range neverGuarded {
		for _, fn := range fns {
			if !funcs[f][fn] {
				t.Errorf("neverGuarded names %s %s, which does not exist (renamed? update the roster)", f, fn)
			}
			if slices.Contains(gotGo[f], fn) || slices.Contains(gotHandlers[f], fn) {
				t.Errorf("%s %s recovers panics; it owns shared Host state and must crash instead (panicguard.go)", f, fn)
			}
		}
	}
}

// localClosures maps the closures a function body assigns to names
// (pump := func(...) {...}) so `go pump(...)` can be checked like a literal.
func localClosures(body *ast.BlockStmt) map[string]*ast.FuncLit {
	out := map[string]*ast.FuncLit{}
	ast.Inspect(body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		id, ok := as.Lhs[0].(*ast.Ident)
		lit, ok2 := as.Rhs[0].(*ast.FuncLit)
		if ok && ok2 {
			out[id.Name] = lit
		}
		return true
	})
	return out
}

// goStmtGuarded reports whether the goroutine g recovers a panic: it is
// `go x.guard(...)`, or its body (a literal, or a local closure) defers
// recoverPanic first, after at most one other defer (wg.Done, close).
func goStmtGuarded(g *ast.GoStmt, locals map[string]*ast.FuncLit) bool {
	if sel, ok := g.Call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "guard" {
		return true
	}
	lit, ok := g.Call.Fun.(*ast.FuncLit)
	if !ok {
		if id, isID := g.Call.Fun.(*ast.Ident); isID {
			lit = locals[id.Name]
		}
	}
	if lit == nil {
		return false
	}
	for i, st := range lit.Body.List {
		if i > 1 {
			break
		}
		d, ok := st.(*ast.DeferStmt)
		if !ok {
			return false
		}
		if sel, ok := d.Call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "recoverPanic" {
			return true
		}
	}
	return false
}

// callsGuardHandler reports whether body returns through guardHandler.
func callsGuardHandler(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "guardHandler" {
				found = true
			}
		}
		return !found
	})
	return found
}
