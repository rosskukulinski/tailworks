package hostd

// Panic isolation in the host agent (issue #896; finding A-01 of
// security/audit-2026-12/architecture.md).
//
// tw-hostd is one process for every tenant on the host (and, in single
// mode, for mgmt too). A Go panic anywhere in it used to end the process:
// one tenant's bug restarted every tenant's nodes and workloads. This file
// recovers panics at goroutine roots that serve one tenant and that hold
// no shared lock and own no shared Host state while they run:
//
//   - request handlers of one tenant's nodes (ingressHandler) and of one
//     instance (hostAPI, egressObjHandler, egressWLHandler, nodeEgress);
//   - per-connection goroutines: an egress TCP tunnel's splice and audit
//     record, a container exec's output pumps;
//   - an instance's process supervisors: the workerd, Node and microVM
//     waiters, onExit, onNodeExit, watchRecovery;
//   - a workload's telemetry: its OTLP config refresh and exports, one cron
//     run, a queue consumer run and its lease extension;
//   - one target of a tenant's path measurement.
//
// A recovered panic ends that goroutine only. It is logged with the tenant,
// workload, role and stack, and counted in tw.host.panics (tw.tenant.id,
// tw.workload, tw.role).
//
// Everything else still crashes the process, on purpose. The host loops
// (heartbeat and assignments, services, cron and queue scheduling, pools,
// GC, the telemetry pipeline), the object and workload state machines
// (deploy, create, join, awaitNode, kill, purge) and the tenant registries
// (netd) update maps under h.mu, or their own locks, in sections that are
// not deferred. A recover there could leave a half-updated state, or a lock
// held forever by a goroutine that no longer exists: a hung host that the
// service manager never restarts is worse than the restart it gives a
// crash. The rule for adding a guard: the goroutine's whole body, and what
// it calls, takes h.mu (or w.mu, inst.mu) only in short sections that
// cannot panic (map reads and writes, field copies), or with defer.
//
// net/http already recovers a handler's panic per connection, so the
// listener survived before this; but it only wrote "http: panic serving" to
// the server's ErrorLog, which hostd's servers discard or leave on stderr:
// no tenant, no count, and the request's connection was dropped.
// guardHandler recovers first, so handlers are logged and counted like the
// goroutines, and the request is answered 500 internal when nothing was
// written yet.

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"sync/atomic"

	"github.com/rosskukulinski/tailworks/netd"
)

// Roles of the goroutines that recover (tw.role; one per line, sorted by
// where they run: tenant node, instance, workload).
const (
	roleIngress       = "ingress"        // ingressHandler: a tenant's nodes → its workload
	roleHostAPI       = "host-api"       // hostAPI: an instance's platform worker → hostd (tail, stores, queues, R2, containers, create, kill)
	roleEgress        = "egress"         // egressObjHandler, egressWLHandler, nodeEgress: an instance's egress proxies
	roleEgressTunnel  = "egress-tunnel"  // serveConnect: a TCP tunnel's splice and its audit record
	roleContainerExec = "container-exec" // containerAPI exec: the stdout and stderr pumps
	roleSupervisor    = "supervisor"     // an instance's process waiters, onExit, onNodeExit, watchRecovery
	roleTelemetry     = "telemetry"      // a workload's OTLP config refresh and its exports
	roleCron          = "cron"           // one scheduled() run
	roleQueue         = "queue"          // a queue consumer run and its lease extension
	rolePathProbe     = "path-probe"     // one target of a tenant's path measurement
)

// attrRole is the metric attribute naming the goroutine's role.
const attrRole = "tw.role"

// registerPanics registers tw.host.panics on the host's registry.
func (t *telemetry) registerPanics() {
	t.panics = t.reg.Counter("tw.host.panics", "{panic}", "Panics recovered at a goroutine root serving one tenant: that goroutine ended, the host kept serving, and the log has the stack (tw.role says which goroutine).",
		attrTenant, attrWorkload, attrRole)
}

// recoverPanic is deferred first thing in a goroutine that may recover (the
// file comment says which may): defer h.recoverPanic(role, tenant, workload).
// It must be the deferred call itself, not called from one, for recover to
// stop the panic.
func (h *Host) recoverPanic(role, tenantID, workload string) {
	if v := recover(); v != nil {
		h.notePanic(role, tenantID, workload, v, debug.Stack())
	}
}

// guard runs f with recoverPanic, for a root that is a method value:
// go h.guard(role, tenant, workload, inst.onExit).
func (h *Host) guard(role, tenantID, workload string, f func()) {
	defer h.recoverPanic(role, tenantID, workload)
	testPanicHook(role, tenantID) // twtestpanic builds only (testpanic_hook.go)
	f()
}

// notePanic logs and counts a recovered panic. The value is redacted like
// every other error hostd logs (netd.Redact); the stack is hostd's own.
func (h *Host) notePanic(role, tenantID, workload string, v any, stack []byte) {
	if h.tel != nil && h.tel.panics != nil {
		h.tel.panics.Add(1, tenantID, workload, role)
	}
	log := h.log
	if log == nil { // a bare Host{} in a unit test
		log = slog.Default()
	}
	log.Error("panic recovered: the goroutine ended, the host keeps serving (issue #896)",
		"role", role, "tenant", tenantID, "workload", workload, "panic", netd.Redact(fmt.Sprint(v)), "stack", string(stack))
}

// guardHandler wraps a request handler that serves one tenant. ids names
// the request's tenant and workload: fixed for an instance's handlers
// (instIDs), by node for a tenant's ingress (ingressIDs). A recovered panic
// is answered 500 internal when the handler had written nothing; once the
// headers (or a hijack) are out, the connection is dropped the way net/http
// drops a panicking handler's (http.ErrAbortHandler, which it logs nothing
// for).
func (h *Host) guardHandler(role string, ids func(*http.Request) (tenantID, workload string), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenantID, workload := ids(r)
		gw := &guardWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			h.notePanic(role, tenantID, workload, v, debug.Stack())
			if gw.wrote.Load() {
				panic(http.ErrAbortHandler)
			}
			writeAPIError(gw, &apiError{Code: "internal", Detail: "hostd hit a bug serving this request and recovered; the host's log has the stack"})
		}()
		testPanicHook(role, tenantID) // twtestpanic builds only (testpanic_hook.go)
		next.ServeHTTP(gw, r)
	})
}

// instIDs names an instance's tenant and workload for guardHandler (a unit
// test's bare instance has no workload).
func instIDs(inst *instance) func(*http.Request) (string, string) {
	return func(*http.Request) (string, string) {
		if inst.w == nil {
			return "", ""
		}
		return inst.w.tenantID, inst.w.name
	}
}

// ingressIDs names the workload a tenant's ingress request is for, by the
// node netd routed it to (one map read; the handler resolves the same
// object again for its own checks).
func (h *Host) ingressIDs(t *tenant) func(*http.Request) (string, string) {
	return func(r *http.Request) (string, string) {
		id := r.Header.Get(netd.HeaderObject)
		h.mu.Lock()
		o := h.byNetd[id]
		h.mu.Unlock()
		if o == nil || o.TenantID != t.id {
			return t.id, ""
		}
		return t.id, o.Workload
	}
}

// guardWriter records whether anything reached the client, so a recovered
// panic knows whether a 500 can still be written. Atomic because a handler
// that streams (container exec) writes from other goroutines.
type guardWriter struct {
	http.ResponseWriter
	wrote atomic.Bool
}

func (g *guardWriter) WriteHeader(code int) {
	g.wrote.Store(true)
	g.ResponseWriter.WriteHeader(code)
}

func (g *guardWriter) Write(p []byte) (int, error) {
	g.wrote.Store(true)
	return g.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the other optional interfaces.
func (g *guardWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *guardWriter) Flush() {
	g.wrote.Store(true)
	http.NewResponseController(g.ResponseWriter).Flush()
}

// Hijack hands the connection over (CONNECT tunnels, WebSocket upgrades);
// nothing can be written through w after it.
func (g *guardWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	g.wrote.Store(true)
	return http.NewResponseController(g.ResponseWriter).Hijack()
}
