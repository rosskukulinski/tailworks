package hostd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/hostd/sandbox"
	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/internal/procsb"
	"github.com/rosskukulinski/tailworks/internal/shutconn"
	"github.com/rosskukulinski/tailworks/netd"
)

// workload is one deployed app of a tenant on this host. At most one
// workerd instance is active; a deploy starts a new one, then switches.
type workload struct {
	h        *Host
	tenantID string
	name     string

	deployMu sync.Mutex // serialises deploys

	mu           sync.Mutex
	tenant       *tenant
	app          *bundle.App
	deploymentID string // the assignment being (or last) deployed
	activeDep    string
	epoch        int64
	status       string
	err          string
	active       *instance
	gate         chan struct{} // non-nil while switching: closed when open
	wl           *object       // the workload entry node
	noFence      bool          // assignment fence=false: stateless, keeps serving without mgmt

	// Tailscale Service (service.go): service is the active deployment's
	// Service; svcAdvertised/svcNetd what the workload node advertises now.
	service       string
	svcMu         sync.Mutex // serialises syncService
	svcAdvertised string
	svcNetd       string
	svcReason     string
	svcFails      int
	svcHealthy    bool

	// placementTargets: what to measure paths to (smart placement).
	placementTargets []string
	cronLast         time.Time       // the last minute whose cron triggers were evaluated (UTC)
	cronRunning      map[string]bool // cron expressions with a run in progress

	// cronHoldEpoch/cronHoldUntil: mgmt is moving the workload off this
	// host and took its cron minute; its triggers stay off here
	// (cronhandover.go, #1130).
	cronHoldEpoch int64
	cronHoldUntil time.Time

	// entryHostname: the latest assignment's WorkloadHostname (entryname.go).
	entryHostname string

	// httpsOn: the workload node serves tailnet HTTPS (tailnethttps.go).
	httpsOn atomic.Bool

	// svcHTTPS: the Service advertisement includes :443 (service.go, #749).
	svcHTTPS bool

	// doRepl is its DO storage replication (docluster.go; nil: none).
	doRepl *DOReplicationStatus
}

// fences reports whether heartbeat loss must stop this workload (stateful,
// or an older mgmt that sent no fence field).
func (w *workload) fences() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.noFence
}

func (w *workload) statusSnapshot() mgmtapi.DeploymentStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := mgmtapi.DeploymentStatus{DeploymentID: w.deploymentID, Status: w.status, Error: w.err}
	if !w.cronLast.IsZero() {
		st.CronLast = w.cronLast.UnixMilli() // cronseed.go: for the workload's next host (#600)
	}
	st.DOReplication = w.doReplicationReportLocked() // docluster.go
	return st
}

func (w *workload) epochNow() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.epoch
}

func (w *workload) isActive() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return liveStatus(w.status) // restart.go: crashloop too
}

func (w *workload) currentWL() *object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wl
}

func (w *workload) current() *instance {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.active
}

// lease is the workload's namespace lease name (one per tenant+workload).
func (w *workload) lease() string { return mgmtapi.LeaseName(w.tenantID, w.name) }

// wantDeploy reports whether assignment a is new for this workload.
func (w *workload) wantDeploy(a mgmtapi.Assignment) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.deploymentID == a.DeploymentID && w.status != "stopped" && w.status != "failed" {
		return false
	}
	if w.deploymentID == a.DeploymentID && w.status == "failed" {
		return false // don't retry a failed deployment in a loop
	}
	w.deploymentID, w.status, w.err = a.DeploymentID, "starting", ""
	w.noFence = a.Fence != nil && !*a.Fence
	if a.Epoch > w.epoch {
		w.epoch = a.Epoch // this host holds the lease at the new epoch now
	}
	return true
}

func (w *workload) fail(depID string, err error) {
	w.mu.Lock()
	if w.deploymentID == depID {
		w.status, w.err = "failed", netd.Redact(err.Error())
	}
	w.mu.Unlock()
	w.h.log.Error("deploy failed", "workload", w.name, "deployment", depID, "err", err)
}

// acquire returns the active instance for one request (waiting while a
// blue/green switch is in progress) and a release func.
func (w *workload) acquire(ctx context.Context) (*instance, func()) {
	for {
		w.mu.Lock()
		g, inst := w.gate, w.active
		if g == nil {
			if inst == nil {
				w.mu.Unlock()
				return nil, func() {}
			}
			inst.inflight.Add(1)
			inst.reqs.Add(1)
			w.mu.Unlock()
			return inst, func() { inst.inflight.Add(-1) }
		}
		w.mu.Unlock()
		select {
		case <-g:
		case <-ctx.Done():
			return nil, func() {}
		}
	}
}

func (w *workload) stopAll() {
	w.mu.Lock()
	inst := w.active
	w.active = nil
	w.status = "stopped"
	w.mu.Unlock()
	if inst != nil {
		inst.stop()
	}
}

// deploy runs one assignment: bundle → config → workerd → nodes → switch.
func (h *Host) deploy(w *workload, a mgmtapi.Assignment) {
	w.deployMu.Lock()
	defer w.deployMu.Unlock()
	// limits.md#deploy-bringup
	ctx, cancel := context.WithTimeout(h.ctx, 2*time.Minute)
	defer cancel()
	st := time.Now()
	t, err := h.ensureTenant(ctx, a.TenantID)
	if err != nil {
		w.fail(a.DeploymentID, err)
		return
	}
	raw, err := h.mgmt.Bundle(ctx, a.BundleURL)
	if err != nil {
		w.fail(a.DeploymentID, fmt.Errorf("fetch bundle: %w", err))
		return
	}
	files, err := bundle.Unpack(raw)
	if err != nil {
		w.fail(a.DeploymentID, err)
		return
	}
	app, err := bundle.Parse(files)
	if err != nil {
		w.fail(a.DeploymentID, err)
		return
	}
	for _, ns := range a.Namespaces {
		if c := app.Classes[ns.Class]; c != nil && len(ns.Tags) > 0 {
			c.Tags = ns.Tags
		}
	}
	if off := nodesFromMgmt(app, a.Namespaces); len(off) > 0 { // nodeless.go (#359)
		h.log.Info("classes without a node of their own (mgmt declares only tailnet.objects)", "workload", w.name, "classes", off)
	}
	// Container classes as mgmt resolved them at deploy (ADR-032 D3): the
	// image refs the polyfill passes and their per-arch pins. A class the
	// bundle doesn't declare is ignored.
	for _, c := range a.Containers {
		if _, ok := app.Containers[c.Class]; ok {
			app.Containers[c.Class] = c
		}
	}
	w.mu.Lock()
	w.tenant = t
	if a.Epoch > w.epoch {
		// Only ever up: a deploy held up (a slow bundle fetch) may finish
		// after a newer assignment raised the epoch (#584), and the epoch
		// is what fencing tokens are built on.
		w.epoch = a.Epoch
	}
	if w.app == nil {
		w.app = app
	}
	w.mu.Unlock()

	// Refuse a tier this host can't run before anything of the workload
	// starts (no node, no workerd).
	tier, err := h.tierFor(app, t)
	if err != nil {
		w.fail(a.DeploymentID, err)
		return
	}
	// Worker secrets, released to this lease holder only (secrets.go).
	if app, err = h.deploySecrets(ctx, w, app, tier); err != nil { // deploylease.go
		w.fail(a.DeploymentID, err)
		return
	}

	// The workload entry node (async; requests wait for it).
	wasKilled := h.entryKilled(w) // undeployrevive.go (#577)
	wl, err := h.ensure(ctx, w, "", w.name, nil, nil, "")
	if err != nil {
		w.fail(a.DeploymentID, fmt.Errorf("workload node: %w", err))
		return
	}
	h.forgetRevivedTombstones(w, wasKilled)
	h.renameEntryNode(w, wl, a.WorkloadHostname) // entryname.go (#714)
	w.mu.Lock()
	w.wl = wl
	w.mu.Unlock()
	if err := h.checkPublicHTTPS(ctx, t, wl, a.Public); err != nil { // publichttps.go
		w.fail(a.DeploymentID, err)
		return
	}
	if err := h.applyTailnetHTTPS(ctx, t, w, wl, app); err != nil { // tailnethttps.go
		w.fail(a.DeploymentID, err)
		return
	}

	if tier == bundle.TierProcess {
		// RT-08: a Node app on a host with NO process sandbox has fully
		// cooperative egress (raw sockets bypass the proxy); on a host that
		// serves other tenants that is a cross-tenant SSRF vector. Under
		// Landlock (TCP pinned to the proxy) or Seatbelt the shared-host
		// rule below decides, as for any process-tier workload.
		if app.Runtime == bundle.RuntimeNode && h.sandbox == SandboxNone && !h.cfg.InsecureSharedHost {
			if others := h.otherTenants(w.tenantID); len(others) > 0 {
				w.fail(a.DeploymentID, &apiError{Code: "egress_unenforced", Detail: fmt.Sprintf(
					"runtime \"node\" on a host serving %d other tenant(s) (%s) with no process sandbox: the Node tier's egress proxy is not an enforcement boundary here (raw sockets bypass it); "+
						"use the workerd runtime, a single-tenant host, Linux with Landlock, or start tw-hostd with -insecure-shared-host (tw up --insecure-shared-host)",
					len(others), strings.Join(others, ","))})
				return
			}
		}
		// microVM workloads are isolated by the jailer + VM, not by the
		// process sandbox, so the shared-host rule applies to the process
		// tier only.
		if err := h.sharedHostCheck(w.tenantID, app); err != nil {
			w.fail(a.DeploymentID, err)
			return
		}
	}
	if err := h.prepareDOStorage(w, a); err != nil { // dostorage.go (#565)
		w.fail(a.DeploymentID, err)
		return
	}
	if app.Runtime == bundle.RuntimeNode || tier == bundle.TierMicroVM {
		// One process / one VM per data directory or volume: the old one
		// releases it before the new one starts.
		h.deploySerial(w, a, app, tier, st)
		return
	}
	inst, err := h.startInstance(w, a.DeploymentID, app, tier)
	if err != nil {
		w.fail(a.DeploymentID, err)
		return
	}
	// Blue/green: new requests wait at the gate while the old instance
	// drains, then go to the new one. Both instances share DO storage, so
	// they never serve at the same time.
	w.mu.Lock()
	if w.deploymentID != a.DeploymentID { // superseded while starting
		w.mu.Unlock()
		inst.stop()
		return
	}
	old := w.active
	gate := make(chan struct{})
	if old != nil {
		w.gate = gate
	}
	w.mu.Unlock()
	if old != nil {
		old.drain(h.cfg.DrainTimeout)
		old.stop()
	}
	w.mu.Lock()
	w.active, w.app, w.activeDep, w.status = inst, app, a.DeploymentID, "active"
	w.service, w.svcFails, w.svcHealthy = a.Service, 0, true // startInstance waited for health
	if w.gate != nil {
		close(w.gate)
		w.gate = nil
	}
	w.mu.Unlock()
	h.rejoinObjects(w, app)
	h.tel.workloadStarted(w) // OTLP config (telemetry.go)
	h.syncService(w, false)
	go h.applyPublic(w, a.DeploymentID, a.Public)
	h.log.Info("deployment active", "workload", w.name, "deployment", a.DeploymentID, "epoch", a.Epoch,
		"tier", tier, "blue_green", old != nil, "ms", time.Since(st).Milliseconds())
}

// otherTenants lists the tenants other than tenantID with a workload
// assigned to this host.
func (h *Host) otherTenants(tenantID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, w := range h.workloads {
		if w.tenantID != tenantID && !seen[w.tenantID] {
			seen[w.tenantID] = true
			out = append(out, w.tenantID)
		}
	}
	sort.Strings(out)
	return out
}

// deploySerial switches a workload stop-then-start. Node-tier runtimes
// (Vercel Workflow's local World, SQLite files) assume one process per
// data directory; a microVM's DO volume (L3) can be attached to one VM
// only, so the old VM drains, unmounts and releases it (helper) before the
// new one attaches it. New requests wait at the gate meanwhile.
func (h *Host) deploySerial(w *workload, a mgmtapi.Assignment, app *bundle.App, tier string, st time.Time) {
	w.mu.Lock()
	old := w.active
	gate := make(chan struct{})
	w.gate = gate
	w.mu.Unlock()
	open := func() {
		w.mu.Lock()
		if w.gate == gate {
			close(gate)
			w.gate = nil
		}
		w.mu.Unlock()
	}
	var drainMS, stopMS int64
	if old != nil {
		t := time.Now()
		old.drain(h.cfg.DrainTimeout)
		drainMS = time.Since(t).Milliseconds()
		t = time.Now()
		old.stop()
		stopMS = time.Since(t).Milliseconds()
	}
	ts := time.Now()
	inst, err := h.startInstance(w, a.DeploymentID, app, tier)
	startMS := time.Since(ts).Milliseconds()
	w.mu.Lock()
	if old != nil && w.active == old {
		w.active = nil
	}
	w.mu.Unlock()
	if err != nil {
		open()
		w.fail(a.DeploymentID, err)
		return
	}
	w.mu.Lock()
	if w.deploymentID != a.DeploymentID { // superseded while starting
		w.mu.Unlock()
		open()
		inst.stop()
		return
	}
	w.active, w.app, w.activeDep, w.status = inst, app, a.DeploymentID, "active"
	w.service, w.svcFails, w.svcHealthy = a.Service, 0, true
	w.mu.Unlock()
	open()
	h.rejoinObjects(w, app)
	h.tel.workloadStarted(w) // OTLP config (telemetry.go)
	h.syncService(w, false)
	go h.applyPublic(w, a.DeploymentID, a.Public)
	h.log.Info("deployment active", "workload", w.name, "deployment", a.DeploymentID, "epoch", a.Epoch,
		"runtime", app.Runtime, "tier", tier, "restart", old != nil, "ms", time.Since(st).Milliseconds(),
		"drain_ms", drainMS, "stop_old_ms", stopMS, "start_ms", startMS, "start_phases", inst.phases)
}

// rejoinObjects: objects of this workload saved from a previous run
// rejoin now (nodes stay online; no auth key, no registration budget),
// once mgmt re-confirmed them for this deployment (rejoinreconfirm.go).
func (h *Host) rejoinObjects(w *workload, app *bundle.App) {
	h.endLingers(w) // fencedrain.go (#1101): fenced nodes still up close first
	var jobs []rejoinJob
	h.mu.Lock()
	for _, o := range h.objects {
		if o.TenantID == w.tenantID && o.Workload == w.name && !o.live && !o.terminal() {
			if rejoinsWith(o, app) {
				jobs = h.rejoinLocked(w, o, jobs)
			}
		}
	}
	h.mu.Unlock()
	go h.rejoinReconfirm(w, jobs)
}

// undeploy stops serving a workload: workerd stops and its nodes close
// (state kept, so they rejoin if the workload comes back).
func (h *Host) undeploy(w *workload, reason string) {
	w.deployMu.Lock()
	defer w.deployMu.Unlock()
	w.mu.Lock()
	inst := w.active
	w.active = nil
	w.status, w.err = "stopped", reason
	t := w.tenant
	w.mu.Unlock()
	// A fenced copy's nodes close first, at once (fencedrain.go, #572): not
	// behind syncService, which waits for a health probe in flight (up to
	// 5 s, #653). Killing a node withdraws its Service advertisements too.
	fence := t != nil && w.fences()
	if fence {
		h.closeNodes(w, t, reason) // before workerd drains
	}
	// Withdraw the Service before stopping, so control stops routing new
	// callers here while the instance goes away.
	h.syncService(w, false)
	if inst != nil {
		inst.stop()
	}
	h.dropPyDedicated(w, "") // pysnapshot_dedicated.go: a cache, made again if it comes back
	// The workload's containers stop with it: on a fence (ADR-028) the
	// parent must not run here any more, and neither may its containers
	// (two live copies under one identity). No grace: VMM SIGKILL.
	if n := h.ctr.destroyWhere(func(k ctrKey) bool { return k.tenant == w.tenantID && k.workload == w.name }, "workload stopped: "+reason, 0); n > 0 {
		h.log.Warn("workload's containers destroyed", "workload", w.name, "n", n, "reason", reason)
	}
	if t == nil {
		return
	}
	if !fence {
		h.closeNodes(w, t, reason)
	}
	h.log.Warn("workload stopped", "workload", w.name, "reason", reason)
}

// ---- instance: one workerd process ----

type instance struct {
	// pyodide is the host's Pyodide bundle dir, for a Python Worker
	// (pyodide.go): workerd reads it, read-only.
	pyodide string
	// pySnapshot is the dir of the Pyodide snapshot tenant-py loads: the
	// baseline (pysnapshot.go), under pyodide, or the deployment's
	// dedicated one (pysnapshot_dedicated.go); "" for none.
	pySnapshot string

	// snapshotRun: a one-off workerd that produces a dedicated Pyodide
	// snapshot (pysnapshot_dedicated.go): no unix sockets under Landlock.
	snapshotRun bool

	h       *Host
	w       *workload
	depID   string
	dir     string
	app     *bundle.App
	res     *gen.Result
	ingress http.Handler
	direct  *http.Client
	// icOnce/ic: the client delivering intercepted container requests
	// (direct's dialer; no timeout, no transparent compression).
	icOnce sync.Once
	ic     *http.Client
	tier   string // bundle.TierProcess | bundle.TierMicroVM
	spec   sandbox.Spec
	// doStorage is the workload's DO storage (process tier), under its
	// tenant's dir; profile is the Seatbelt profile it runs under, if any.
	doStorage string
	profile   string
	// Landlock: workerd's inherited ingress listener and the loopback
	// ports of its outbound services.
	ingressLn *net.UnixListener
	loopPorts []uint16

	node *nodeProc // Node process tier (runtime "node"); nil for workerd

	// doc: replicated DO storage (docluster.go); nil: local disk.
	doc *doCluster

	// stackMaps: the bundle's parsed source maps (stackmap.go);
	// inspector: workerd's inspector address, if on (inspector.go).
	stackMaps stackMaps
	inspector string

	phases map[string]int64 // startInstance's phases (ms), for the deploy log

	inflight atomic.Int64
	reqs     atomic.Int64
	stopping atomic.Bool

	// stopMu serialises stop(): a second caller returns only once the
	// instance is stopped (liveinstances.go, #1110).
	stopMu sync.Mutex

	// flows: open connect() sockets (connect.go).
	flows tcpFlows

	mu       sync.Mutex
	cmd      *exec.Cmd
	vm       sandbox.VM // microVM tier: the running sandbox
	exited   chan struct{}
	servers  []*http.Server
	nonces   gen.NonceCache // egress MAC replay cache (RT-05)
	restarts int
	started  time.Time

	// Restart policy (restart.go): ready once the instance was healthy;
	// gaveUp/startErr when it kept exiting before that.
	ready    atomic.Bool
	gaveUp   atomic.Bool
	startErr error
}

// tierFor picks a deployment's isolation tier: the bundle's tailworks.jsonc
// "tier", else the tenant's, else process. It never downgrades: a
// microvm deployment on a host without a microVM backend (macOS, no KVM, the
// backend gone since registration) is refused with tier_unavailable, which
// the host reports to mgmt as the deployment's error (ADR-032 D5b). The one
// exception is explicit local development (Config.ForceProcessTier, tailworks
// dev), which runs everything in the process tier and says so.
func (h *Host) tierFor(app *bundle.App, t *tenant) (string, error) {
	tier := app.Tier
	if tier == "" && t != nil {
		tier = t.info.Tier
	}
	if tier != bundle.TierMicroVM {
		return bundle.TierProcess, nil
	}
	if h.cfg.ForceProcessTier {
		h.log.Info("microvm tier requested; running it in the process tier (ForceProcessTier: explicit local development)", "app", app.Name)
		return bundle.TierProcess, nil
	}
	if h.cfg.VM == nil {
		return "", errTierUnavailable(app.Name)
	}
	return bundle.TierMicroVM, nil
}

// errTierUnavailable refuses a microvm deployment on a host that can't run
// microVMs. It is never run in the process tier instead: the workload asked
// for VM isolation (ADR-032 D5b).
func errTierUnavailable(app string) *apiError {
	return &apiError{Code: "tier_unavailable", Detail: fmt.Sprintf(
		"%q asks for the microvm tier, but this host has no microVM backend (Linux with KVM and tw-vmhelper); it is not run in the process tier instead. "+
			"Set the tier up here (`sudo tw host setup --microvm`, then restart tw-hostd), deploy to a host that offers it, or set \"tier\": \"process\" in tailworks.jsonc", app)}
}

func (h *Host) startInstance(w *workload, depID string, app *bundle.App, tier string) (*instance, error) {
	h.mu.Lock()
	h.instSeq++
	n := h.instSeq
	h.mu.Unlock()
	if app.Runtime == bundle.RuntimeNode && tier == bundle.TierMicroVM {
		return h.startNodeVMInstance(w, depID, app, n) // nodevm.go (#972)
	}
	if app.Runtime == bundle.RuntimeNode {
		return h.startNodeInstance(w, depID, app, n)
	}
	dir := h.instanceDir(n)
	pyDir, err := h.pyodideFor(app, tier) // pyodide.go
	if err != nil {
		return nil, err
	}
	opts := gen.Options{
		Dir:          dir,
		DOStorage:    filepath.Join(h.tenantDir(w.tenantID), "workloads", w.name, "do"),
		DeploymentID: depID,
		Workload:     w.name,
		HeapMiB:      h.workerdHeapMiB(),
		// Experimental compatibility flags (gen/compatflags.go, #337).
		AllowExperimentalFlags: h.cfg.AllowExperimentalFlags,
		WorkerdBin:             h.cfg.WorkerdBin,
	}
	vmTier := tier == bundle.TierMicroVM
	if vmTier {
		// The guest's workerd listens on its NIC and reaches hostd only via
		// the gateway (host netd's userspace stack); DO storage is the
		// workload's persistent volume, mounted at proto.DODir (L3).
		gw := proto.GatewayIP
		opts.Guest = &gen.GuestNet{
			Ingress:   fmt.Sprintf("*:%d", proto.IngressPort),
			EgressObj: fmt.Sprintf("%s:%d", gw, proto.EgressObj),
			EgressWL:  fmt.Sprintf("%s:%d", gw, proto.EgressWL),
			HostAPI:   fmt.Sprintf("%s:%d", gw, proto.HostAPI),
			DOStorage: proto.DODir,
		}
	}
	// Under Landlock (Linux), workerd gets no AF_UNIX sockets at all: its
	// three outbound services are hostd loopback TCP listeners (Landlock
	// pins its connects to exactly these ports; a per-instance token keeps
	// other local processes out) and its ingress listener is an inherited
	// fd. So it can't connect to any unix socket on the host.
	var loop map[string]net.Listener
	var token string
	if !vmTier && h.sandbox == SandboxLandlock {
		loop = map[string]net.Listener{}
		for _, k := range []string{"obj", "wl", "api"} {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				for _, l := range loop {
					l.Close()
				}
				return nil, err
			}
			loop[k] = ln
		}
		var tb [32]byte
		rand.Read(tb[:])
		token = fmt.Sprintf("%x", tb)
		opts.Loopback = &gen.LoopbackNet{EgressObj: loop["obj"].Addr().String(), EgressWL: loop["wl"].Addr().String(),
			HostAPI: loop["api"].Addr().String(), Token: token}
	}
	dc, err := h.doClusterSetup(w, app, tier, &opts) // docluster.go
	if err != nil {
		for _, l := range loop {
			l.Close()
		}
		return nil, err
	}
	pd := h.pyDedicatedFor(w, depID, app, tier, pyDir, opts) // pysnapshot_dedicated.go
	opts.PyDedicated = pd != nil
	t0 := time.Now()
	res, err := gen.Generate(app, opts)
	if err != nil {
		for _, l := range loop {
			l.Close()
		}
		dc.close()
		return nil, err
	}
	inst := &instance{h: h, w: w, depID: depID, dir: dir, app: app, res: res, tier: tier, doStorage: opts.DOStorage,
		phases: map[string]int64{"generate": time.Since(t0).Milliseconds()}}
	inst.doc = dc
	inst.pyodide = pyDir
	if !vmTier {
		inst.pySnapshot = h.servingPySnapshot(pd, res, app, pyDir) // pysnapshot_dedicated.go
	}
	var vol *sandbox.Volume
	if vmTier {
		// The DO volume's key comes from mgmt custody, released only to the
		// namespace lease holder at this epoch; it stays in hostd memory
		// and the helper (dm-crypt), never on disk or in the guest.
		w.mu.Lock()
		epoch := w.epoch
		w.mu.Unlock()
		ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
		tk := time.Now()
		key, err := h.mgmt.VolumeKey(ctx, w.tenantID, w.name, epoch)
		cancel()
		inst.phases["volume_key"] = time.Since(tk).Milliseconds()
		if err != nil {
			return nil, fmt.Errorf("DO volume key: %w", err)
		}
		vol = &sandbox.Volume{Path: h.volumePath(w), Name: w.tenantID + "/" + w.name, Epoch: epoch, Key: key, SizeMiB: h.cfg.VMVolumeMiB}
		inst.doStorage = "volume:" + vol.Path
	}
	if vmTier {
		inst.ingress = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			vm := inst.currentVM()
			if vm == nil {
				netd.WriteError(rw, &netd.Error{Code: netd.CodeUpstreamUnavailable, Detail: "microVM is not running"})
				return
			}
			vm.Ingress().ServeHTTP(rw, r)
		})
		inst.direct = directClient(func(ctx context.Context, _, _ string) (net.Conn, error) { // instadmin.go
			vm := inst.currentVM()
			if vm == nil {
				return nil, errors.New("microVM is not running")
			}
			return vm.DialGuest(ctx)
		})
		hc, _ := json.Marshal(map[string]any{"tw": map[string]any{"kind": "admin", "op": "health"}})
		inst.spec = sandbox.Spec{
			ID:          fmt.Sprintf("i%d", n),
			AppDir:      dir,
			WorkerdArgs: append([]string{"serve", "config.capnp", "--experimental"}, guestPyodideArgs(app)...), // pyodide.go
			HealthCF:    string(hc),
			Debug:       h.cfg.VMDebug,
			Volume:      vol,
			Log:         h.log.With("workload", w.name),
			Handlers: map[uint16]http.Handler{
				proto.EgressObj: h.egressObjHandler(inst),
				proto.EgressWL:  h.egressWLHandler(inst),
				proto.HostAPI:   h.hostAPI(inst),
			},
		}
		inst.spec.PySnapshotSHA256 = h.guestPySnapshotFor(pd, res, app, dir) // pysnapshot_dedicated.go
	} else {
		inst.ingress = netd.UnixUpstream(res.Sockets.Ingress)
		inst.direct = directClient(func(ctx context.Context, _, _ string) (net.Conn, error) { // instadmin.go
			return (&net.Dialer{}).DialContext(ctx, "unix", res.Sockets.Ingress)
		})
		if loop != nil {
			// workerd's ingress listener, created here and inherited.
			ln, err := net.Listen("unix", res.Sockets.Ingress)
			if err != nil {
				for _, l := range loop {
					l.Close()
				}
				inst.stop()
				return nil, err
			}
			os.Chmod(res.Sockets.Ingress, 0o600)
			inst.ingressLn = ln.(*net.UnixListener)
			inst.ingressLn.SetUnlinkOnClose(true)
			for k, hd := range map[string]http.Handler{
				"obj": h.egressObjHandler(inst), "wl": h.egressWLHandler(inst), "api": h.hostAPI(inst),
			} {
				srv := &http.Server{Handler: localToken(token, hd), ReadHeaderTimeout: 30 * time.Second}
				inst.servers = append(inst.servers, srv)
				inst.loopPorts = append(inst.loopPorts, uint16(loop[k].Addr().(*net.TCPAddr).Port))
				go srv.Serve(loop[k])
			}
		}
		for sock, hd := range map[string]http.Handler{
			res.Sockets.EgressObj: h.egressObjHandler(inst),
			res.Sockets.EgressWL:  h.egressWLHandler(inst),
			res.Sockets.HostAPI:   h.hostAPI(inst),
		} {
			if loop != nil {
				break
			}
			ln, err := net.Listen("unix", sock)
			if err != nil {
				inst.stop()
				return nil, err
			}
			os.Chmod(sock, 0o600)
			// Only this instance's own (sandboxed) workerd may use its
			// egress and host API sockets, not another tenant's.
			ln = procsb.Guard(ln, inst.ownsPID)
			ln = shutconn.Listener(ln) // macOS: a forked child may hold the socket (#784)
			srv := &http.Server{Handler: hd, ReadHeaderTimeout: 30 * time.Second}
			inst.servers = append(inst.servers, srv)
			go srv.Serve(ln)
		}
	}
	tsp := time.Now()
	if err := inst.spawn(); err != nil {
		inst.stop()
		return nil, err
	}
	inst.phases["spawn"] = time.Since(tsp).Milliseconds()
	th := time.Now()
	if err := inst.waitHealthy(20 * time.Second); err != nil {
		inst.stop()
		return nil, err
	}
	inst.ready.Store(true) // from now on a crash restarts forever (restart.go)
	inst.phases["health"] = time.Since(th).Milliseconds()
	return inst, nil
}

// sharedHostCheck refuses a process-tier deployment of tenant (app) when
// this host must not be shared and another tenant already runs process-tier
// workloads here:
//   - no process sandbox (Linux without Landlock, or -sandbox none):
//     tenants' code shares one uid and could read each other's keys;
//   - this user can reach a container engine's socket or is in its group
//     (procsb.ScanHostSockets Hard): root-equivalent for hostd itself, so
//     only a dedicated user fixes it;
//   - this user can reach the system tailscaled's socket (the host's own
//     tailnet identity) or the root microVM helper's (procsb.HostSockets
//     ViaUnix) AND some workload could use it: the sandbox is not
//     Landlock+seccomp, or a Node app listens on a unix socket (that mode
//     keeps AF_UNIX). With every workload denied AF_UNIX, those sockets
//     are out of reach and the host may be shared.
//
// Config.InsecureSharedHost (tw-hostd -insecure-shared-host) allows all.
func (h *Host) sharedHostCheck(tenant string, app *bundle.App) error {
	if h.cfg.InsecureSharedHost {
		return nil
	}
	hs := h.hostSockets()
	viaUnix := hs.ViaUnix()
	var why string
	switch {
	case h.sandbox == SandboxNone:
		why = "this host has no process sandbox (" + h.noSandboxReason() + ")"
	case len(hs.Hard) > 0:
		why = "this user can reach " + strings.Join(hs.Hard, ", ") + " (root-equivalent for tw-hostd itself)"
	case viaUnix != "" && h.sandbox != SandboxLandlock:
		why = "this user can reach " + viaUnix + " and the " + h.sandbox + " sandbox doesn't deny unix sockets"
	case viaUnix != "" && (nodeListensUnix(app) || h.anyNodeListensUnix()):
		why = "this user can reach " + viaUnix + " and a Node app listens on a unix socket (that mode keeps AF_UNIX sockets)"
	default:
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, o := range h.workloads {
		if o.tenantID == tenant {
			continue
		}
		o.mu.Lock()
		busy := o.active != nil && o.active.tier != bundle.TierMicroVM
		o.mu.Unlock()
		if busy {
			return fmt.Errorf("sandbox_unavailable: %s, so it runs process-tier workloads of one tenant only, and tenant %s already runs here; fix: run tailworks as a dedicated user that can't reach those sockets and isn't in the docker/podman/lxd groups, enable Landlock, use TCP listen mode for Node apps, or deploy with tier \"microvm\"; or start tw-hostd with -insecure-shared-host (tenants are then NOT isolated from each other)", why, o.tenantID)
		}
	}
	return nil
}

func nodeListensUnix(app *bundle.App) bool {
	return app != nil && app.Runtime == bundle.RuntimeNode && app.Node.Listen == "unix"
}

// anyNodeListensUnix: some active or pending workload is a unix-listening
// Node app.
func (h *Host) anyNodeListensUnix() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.workloads {
		w.mu.Lock()
		u := nodeListensUnix(w.app)
		w.mu.Unlock()
		if u {
			return true
		}
	}
	return false
}

// hostSockets is procsb.ScanHostSockets, overridable in tests.
func (h *Host) hostSockets() procsb.HostSockets {
	if h.cfg.HostSockets != nil {
		return h.cfg.HostSockets()
	}
	return procsb.ScanHostSockets()
}

func (h *Host) noSandboxReason() string {
	if h.cfg.Sandbox == SandboxNone {
		return "started with -sandbox none"
	}
	if runtime.GOOS == "linux" {
		_, err := procsb.ABI()
		return fmt.Sprintf("Landlock unavailable: %v", err)
	}
	return "no sandbox on " + runtime.GOOS
}

// localToken admits only requests carrying the instance's loopback token
// (gen.LocalTokenHeader, injected by workerd's config), and strips it.
func localToken(token string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			// workerd injects no headers on CONNECT: the tunnel's
			// preamble carries the token (connect.go).
			h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), localTokenKey{}, token)))
			return
		}
		got := r.Header.Get(gen.LocalTokenHeader)
		r.Header.Del(gen.LocalTokenHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			netd.WriteError(w, &netd.Error{Code: "forbidden", Detail: "not this instance's workerd"})
			return
		}
		h.ServeHTTP(w, r)
	})
}

// instanceDir is a fresh instance's run dir. Its name is unguessable: on
// Linux kernels whose Landlock can't refuse unix-socket connects (ABI < 9),
// a sandboxed workload can't list the run dir or read /proc/net/unix, so it
// can't find another instance's workerd ingress socket either.
func (h *Host) instanceDir(n int) string {
	var b [8]byte
	rand.Read(b[:])
	return filepath.Join(h.cfg.RunDir, fmt.Sprintf("i%d-%x", n, b))
}

// ownsPID reports whether pid is this instance's process or a descendant.
func (inst *instance) ownsPID(pid int) bool {
	inst.mu.Lock()
	cmd := inst.cmd
	inst.mu.Unlock()
	return cmd != nil && cmd.Process != nil && procsb.Descends(pid, cmd.Process.Pid)
}

// volumePath is the (tenant, workload) DO volume image (microVM tier): a
// LUKS2 image under the tenant's 0700 dir.
func (h *Host) volumePath(w *workload) string {
	return filepath.Join(h.tenantDir(w.tenantID), "workloads", w.name, "do.img")
}

func (inst *instance) currentVM() sandbox.VM {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.vm
}

// bootVM starts (or restarts) the instance's microVM. Firecracker exiting
// for any reason other than stop() is handled like a workerd crash.
func (inst *instance) bootVM() error {
	// limits.md#vm-boot
	ctx, cancel := context.WithTimeout(inst.h.ctx, 60*time.Second)
	defer cancel()
	vm, err := inst.h.cfg.VM.Boot(ctx, inst.bootSpec()) // nodevm.go: a Node guest's fresh secrets
	if err != nil {
		return err
	}
	ex := make(chan struct{})
	inst.mu.Lock()
	if err := inst.joinLocked(); err != nil { // liveinstances.go: stopped while booting, or the host is closing
		inst.mu.Unlock()
		vm.Stop()
		return err
	}
	inst.vm, inst.exited, inst.started = vm, ex, time.Now()
	inst.mu.Unlock()
	go func() {
		defer inst.h.recoverPanic(roleSupervisor, inst.w.tenantID, inst.w.name) // panicguard.go (#896)
		<-vm.Done()
		inst.mu.Lock()
		if inst.vm == vm {
			inst.vm = nil
		}
		inst.mu.Unlock()
		close(ex)
		if err := vm.Err(); err != nil {
			inst.h.log.Warn("microVM exited", "workload", inst.w.name, "err", err)
		}
		inst.onExit()
	}()
	return nil
}

func (inst *instance) spawn() error {
	if inst.node != nil && inst.tier != bundle.TierMicroVM { // a Node guest boots below
		return inst.spawnNode()
	}
	if inst.tier == bundle.TierMicroVM {
		return inst.bootVM()
	}
	// Size-capped: a noisy workload can't fill the disk (ADR-045).
	logf, err := obs.OpenRotating(filepath.Join(inst.dir, "workerd.log"), inst.h.tel.opt.AppLogMax)
	if err != nil {
		return err
	}
	cmd, err := inst.workerdCommand()
	if err != nil {
		logf.Close()
		return err
	}
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.Dir = inst.dir
	cmd.WaitDelay = exitPipeWait // restart.go: a surviving child can't hide the exit
	// Its own process group: a sandboxed workerd may signal only itself and
	// its group (seccomp), never hostd's.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ex, err := inst.startProc(cmd) // liveinstances.go (#1110): not once stop() or Close began
	for _, f := range cmd.ExtraFiles {
		f.Close() // the child has its copy
	}
	if err != nil {
		logf.Close()
		return err
	}
	inst.h.children.add(cmd.Process.Pid, "workerd "+inst.w.name) // childreap.go
	go func() {
		defer inst.h.recoverPanic(roleSupervisor, inst.w.tenantID, inst.w.name) // panicguard.go (#896)
		cmd.Wait()
		logf.Close()
		// Nothing of the old workerd may outlive it (restart.go, #43).
		if err := reapGroup(cmd.Process.Pid); err != nil {
			inst.h.log.Warn("workerd's process group", "workload", inst.w.name, "err", err)
		} else {
			inst.h.children.remove(cmd.Process.Pid)
		}
		close(ex)
		inst.onExit()
	}()
	return nil
}

func (inst *instance) logTail(n int) string {
	b, _ := os.ReadFile(filepath.Join(inst.dir, "workerd.log"))
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(bytes.TrimSpace(b))
}

func (inst *instance) waitHealthy(d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		code, _, err := inst.admin(map[string]any{"kind": "admin", "op": "health"}) // instadmin.go
		if err == nil && code == 200 {
			return nil
		}
		inst.mu.Lock()
		ex, restarts := inst.exited, inst.restarts // onExit bumps restarts under mu (#181)
		inst.mu.Unlock()
		select {
		case <-ex:
			if restarts == 0 {
				time.Sleep(50 * time.Millisecond)
			}
		default:
		}
		if err := inst.startupError(); err != nil { // restart.go: kept exiting
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("workerd did not become healthy: %s", inst.logTail(4096))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// interceptClient sends intercepted container requests to the platform
// (ADR-032 D4). Like direct, but streaming: no overall timeout, no
// redirects followed, bodies passed through unchanged.
func (inst *instance) interceptClient() *http.Client {
	inst.icOnce.Do(func() {
		tr := &http.Transport{DisableCompression: true, ResponseHeaderTimeout: 5 * time.Minute, MaxResponseHeaderBytes: runtimeHeaderMax} // instadmin.go (#1107)
		if t, ok := inst.direct.Transport.(*http.Transport); ok {
			tr.DialContext = t.DialContext
			tr.IdleConnTimeout = t.IdleConnTimeout // below the server's idle close (#309)
		}
		inst.ic = &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	})
	return inst.ic
}

func (inst *instance) drain(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for inst.inflight.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func (inst *instance) stop() {
	inst.stopMu.Lock() // liveinstances.go (#1110): every caller waits until it is stopped
	defer inst.stopMu.Unlock()
	if !inst.stopping.CompareAndSwap(false, true) {
		return
	}
	defer inst.left() // liveinstances.go
	// A Node guest (nodevm.go) stops as a VM, below.
	if inst.node != nil && inst.tier != bundle.TierMicroVM {
		inst.stopNode()
		if os.Getenv("TW_KEEP_INSTANCES") == "" {
			os.RemoveAll(inst.dir)
		}
		return
	}
	inst.mu.Lock()
	cmd, ex, vm := inst.cmd, inst.exited, inst.vm
	inst.mu.Unlock()
	if vm != nil {
		vm.Stop()
	}
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-ex:
		case <-time.After(inst.doStopWait()): // docluster.go: a cluster instance hands its objects off
			cmd.Process.Kill()
			<-ex
		}
	}
	inst.doc.close() // docluster.go: no bucket access after the process
	for _, s := range inst.servers {
		s.Close()
	}
	inst.flows.closeAll()
	if inst.ingressLn != nil {
		inst.ingressLn.Close()
	}
	if os.Getenv("TW_KEEP_INSTANCES") == "" {
		os.RemoveAll(inst.dir)
	}
}

// macKey is the instance root key hostd issues and verifies create tickets
// and egress MACs with ("" for instances without generated config, e.g. in
// tests: then no ticket is issued and none verifies).
func (i *instance) macKey() string {
	if i == nil || i.res == nil {
		return ""
	}
	return i.res.MACKey
}
