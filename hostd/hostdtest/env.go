package hostdtest

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/image"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/hostd/r2"
	"github.com/rosskukulinski/tailworks/hostd/sandbox"
	"github.com/rosskukulinski/tailworks/internal/procsb"
	"github.com/rosskukulinski/tailworks/mgmt"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tsnet"
)

// Options configure an Env.
type Options struct {
	ControlURL     string // passed to hostd (overrides the tenant's)
	Fake           fakemgmt.Config
	Tenant         mgmtapi.Tenant
	HostnamePrefix string
	Ephemeral      bool
	KillTombstone  time.Duration
	HeartbeatEvery time.Duration
	Verbose        bool
	// VM and VMDebug are passed to hostd (microVM tier).
	VM      sandbox.Backend
	VMDebug bool
	// Sandbox is hostd's process-tier sandbox ("" = none unless
	// $TW_TEST_SANDBOX is set, "auto", "seatbelt", "landlock", "none").
	Sandbox string
	// InsecureSharedHost: see hostd.Config.
	InsecureSharedHost bool
	// HostSockets: see hostd.Config.
	HostSockets func() procsb.HostSockets
	// AllowSiblingEgress is passed to hostd (same-host object hairpins).
	AllowSiblingEgress bool
	// Containers, Images and the Container* limits are passed to hostd
	// (ADR-032 ctx.container).
	Containers        sandbox.ContainerBackend
	Images            *image.Store
	ContainerIdle     time.Duration
	ContainerGrace    time.Duration
	ContainerCapacity hostd.ContainerCapacity
	ContainerQuota    hostd.ContainerQuota
	ContainerMaxLife  time.Duration
	ContainerInternet *hostd.ContainerInternet

	// WorkerInternet is passed to hostd (nil: Workers have no internet
	// path, so tests never reach the real internet).
	WorkerInternet *hostd.ContainerInternet
	// InternetFlowRate is hostd.Config.InternetFlowRate (0: netd's default).
	InternetFlowRate int

	// FenceAfter is passed to hostd (0: its default).
	FenceAfter time.Duration
	// PublicListen is passed to hostd (ADR-029 public nodes; tests inject a
	// listener of *ipn.FunnelConn because testcontrol has no certificates).
	PublicListen func(srv *tsnet.Server) (net.Listener, error)

	// GeoIP is passed to hostd (request.cf geolocation of public requests).
	GeoIP func(netip.Addr) map[string]any

	// TailnetHTTPSCert is passed to hostd (tailnet.https; testcontrol
	// issues no real certificates).
	TailnetHTTPSCert netd.HTTPSCertFunc
	// CronTimeout is passed to hostd (cron trigger run limit).
	CronTimeout time.Duration
	// CronClock is passed to hostd (the cron loop's clock; tests that tick
	// the scheduler themselves).
	CronClock func() time.Time

	// QueueVisibility is passed to hostd (how long a claimed queue batch
	// stays hidden; short in tests of crash recovery).
	QueueVisibility time.Duration

	// PyodideDir is passed to hostd (Python Workers' Pyodide bundles).
	PyodideDir string
	// Telemetry is passed to hostd (ADR-045).
	Telemetry hostd.TelemetryOptions

	// R2 is passed to hostd (R2 bucket blobs; nil: its default, files
	// under its data dir).
	R2 r2.Backend
	// R2GC is passed to hostd (zero Grace: 50 ms, so tests see a
	// superseded blob go soon after the platform drops it; zero
	// SweepEvery: no sweep).
	R2GC r2.GCOptions

	// Backend is the mgmt hostd talks to: BackendFake ("" too) or
	// BackendReal (realmgmt.go). Fake is ignored with BackendReal.
	Backend string

	// MgmtClock is the real mgmt's clock and its store's (BackendReal
	// only; nil: the real time). Tests that age leases move it forward.
	MgmtClock mgmt.Clock

	// Workerd is the workerd binary hostd runs ("": nettest.WorkerdBinary).
	// A test can wrap the real one (kvclock_test.go skews its clock).
	Workerd string

	// Logger is hostd's logger (and fakemgmt's), for a test that reads the
	// host's log lines (nil: discarded, or stderr with Verbose).
	Logger *slog.Logger
}

// Env is fakemgmt (on a unix socket) plus one running tw-hostd.
type Env struct {
	T        testing.TB
	FM       *fakemgmt.Server // nil with BackendReal
	Mgmt     *mgmtapi.Client  // CLI-side client
	Host     *hostd.Host
	TenantID string
	Dir      string

	// cfg is the hostd config (hosts.go: Restart, StartHost).
	cfg hostd.Config

	// Hooks are the backend's test controls (fakemgmt's, or realmgmt.go's
	// for the real mgmt); RealMgmt is the real mgmt (nil with fakemgmt).
	Hooks    Hooks
	RealMgmt *mgmt.Mgmt
}

// Start starts fakemgmt, creates the tenant and starts hostd.
func Start(t testing.TB, o Options) *Env {
	t.Helper()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	if o.Workerd != "" {
		wd = o.Workerd
	}
	if !HasNode() {
		t.Skip("node not available (needed to bundle apps)")
	}
	dir, err := ShortDir("tw-hd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ReapLeftovers(t, dir) // leftovers.go (#1110): every host in dir is closed by now
		if os.Getenv("TW_KEEP_INSTANCES") == "" {
			os.RemoveAll(dir)
		}
	})
	var log *slog.Logger
	if o.Verbose || os.Getenv("TW_TEST_LOG") != "" {
		log = slog.New(netd.NewRedactingHandler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
		o.Fake.Logger = log
	}
	if o.Logger != nil {
		log = o.Logger
		o.Fake.Logger = log
	}
	if o.Backend == BackendReal {
		return startReal(t, o, dir, wd, log)
	}
	fm := fakemgmt.New(o.Fake)
	sock := filepath.Join(dir, "mgmt.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	// Every request and response between hostd and the fake is checked
	// against api/openapi.yaml: a shape drift on either side fails the test.
	val, err := v1.NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: val.Middleware(func(err error) { t.Errorf("mgmt /v1 spec violation: %v", err) })(fm)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	cli, _ := mgmtapi.NewClient("unix://" + sock)
	ctx := context.Background()
	var tr struct {
		TenantID string `json:"tenantID"`
	}
	if err := cli.Do(ctx, "POST", "/v1/tenants", tenantCreate(o.Tenant), &tr); err != nil {
		t.Fatal(err)
	}
	hc, _ := mgmtapi.NewClient("unix://" + sock)
	if o.Images != nil && o.Images.Puller == nil && o.Fake.RegistryDir != "" {
		// hostd pulls pinned images as host h1 (the fake applies the host
		// rules to callers naming a host).
		pc, _ := mgmtapi.NewClient("unix://" + sock)
		pc.HostID = "h1"
		o.Images.Puller = image.RegistryPuller{Client: pc.OCI()}
	}
	cfg := hostConfig(o, dir, wd, log, hc)
	h, err := hostd.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return &Env{T: t, FM: fm, Mgmt: cli, Host: h, TenantID: tr.TenantID, Dir: dir, cfg: cfg, Hooks: fm}
}

// hostConfig is the hostd config for o, talking to mgmt through hc.
func hostConfig(o Options, dir, wd string, log *slog.Logger, hc *mgmtapi.Client) hostd.Config {
	if o.HeartbeatEvery == 0 {
		o.HeartbeatEvery = 200 * time.Millisecond
	}
	return hostd.Config{
		HostID: "h1", Mgmt: hc, DataDir: filepath.Join(dir, "data"), RunDir: filepath.Join(dir, "run"),
		WorkerdBin: wd, HeartbeatEvery: o.HeartbeatEvery, Ephemeral: o.Ephemeral, ControlURL: o.ControlURL,
		KillTombstone: o.KillTombstone, HostnamePrefix: o.HostnamePrefix, Logger: log,
		VM: o.VM, VMDebug: o.VMDebug, Sandbox: testSandbox(o.Sandbox), InsecureSharedHost: o.InsecureSharedHost, HostSockets: o.HostSockets, AllowSiblingEgress: o.AllowSiblingEgress,
		Containers: o.Containers, Images: o.Images, ContainerIdle: o.ContainerIdle, ContainerGrace: o.ContainerGrace,
		ContainerCapacity: o.ContainerCapacity, ContainerQuota: o.ContainerQuota, ContainerMaxLife: o.ContainerMaxLife,
		ContainerInternet: o.ContainerInternet, FenceAfter: o.FenceAfter, WorkerInternet: o.WorkerInternet,
		InternetFlowRate: o.InternetFlowRate,
		PublicListen:     o.PublicListen,
		GeoIP:            o.GeoIP,
		CronTimeout:      o.CronTimeout, CronClock: o.CronClock,
		Telemetry: o.Telemetry,
		R2:        o.R2,
		R2GC:      testR2GC(o.R2GC),

		QueueVisibility: o.QueueVisibility,

		PyodideDir: o.PyodideDir,

		TailnetHTTPSCert: o.TailnetHTTPSCert,
	}
}

func testR2GC(o r2.GCOptions) r2.GCOptions {
	if o.Grace == 0 {
		o.Grace = 50 * time.Millisecond
	}
	if o.SweepEvery == 0 {
		o.SweepEvery = -1
	}
	return o
}

// tenantCreate is the spec's TenantCreate body (no read-only fields).
func tenantCreate(t mgmtapi.Tenant) map[string]any {
	m := map[string]any{"tailnet": t.Tailnet, "mintMode": t.MintMode}
	for k, v := range map[string]string{"controlURL": t.ControlURL, "apiKeyFile": t.APIKeyFile, "oauthClientFile": t.OAuthClientFile, "tier": t.Tier, "tenantID": t.TenantID} {
		if v != "" {
			m[k] = v
		}
	}
	if t.RegistrationsPerMinute > 0 {
		m["registrationsPerMinute"] = t.RegistrationsPerMinute
	}
	if t.MaxObjects > 0 {
		m["maxObjects"] = t.MaxObjects
	}
	return m
}

// AddTenant creates another tenant in fakemgmt and returns an Env view of
// it (same mgmt and host; Deploy/WaitActive/WaitObject act for it).
func (e *Env) AddTenant(t mgmtapi.Tenant) *Env {
	e.T.Helper()
	var tr struct {
		TenantID string `json:"tenantID"`
	}
	if err := e.Mgmt.Do(context.Background(), "POST", "/v1/tenants", tenantCreate(t), &tr); err != nil {
		e.T.Fatal(err)
	}
	c := *e
	c.TenantID = tr.TenantID
	return &c
}

// Deploy builds appDir and deploys it as workload; it returns the deployment ID.
func (e *Env) Deploy(appDir, workload string, vars map[string]string) string {
	e.T.Helper()
	files, err := Build(appDir, vars)
	if err != nil {
		e.T.Fatal(err)
	}
	var resp mgmtapi.DeployResponse
	if err := e.Mgmt.Do(context.Background(), "POST", "/v1/deployments",
		mgmtapi.DeployRequest{TenantID: e.TenantID, Workload: workload, Bundle: MustTar(files)}, &resp); err != nil {
		e.T.Fatal(err)
	}
	return resp.DeploymentID
}

// Audit fetches the audit page for an object ("" = everything).
func (e *Env) Audit(objectID string) mgmtapi.AuditResponse {
	e.T.Helper()
	var resp mgmtapi.AuditResponse
	path := "/v1/audit?limit=500"
	if objectID != "" {
		path += "&object=" + objectID
	}
	if err := e.Mgmt.Do(context.Background(), "GET", path, nil, &resp); err != nil {
		e.T.Logf("audit: %v", err)
	}
	return resp
}

// DeployNode builds a runtime "node" app and deploys it as workload.
func (e *Env) DeployNode(appDir, workload string, vars map[string]string) string {
	e.T.Helper()
	files, err := BuildNode(appDir, vars)
	if err != nil {
		e.T.Fatal(err)
	}
	return e.DeployFiles(files, workload)
}

// DeployBuilt deploys bundle files with images tw deploy built and pushed
// (DeployRequest.ContainerImages); mgmt's refusal is returned.
func (e *Env) DeployBuilt(files map[string][]byte, workload string, built map[string]mgmtapi.BuiltImages) (string, error) {
	var resp mgmtapi.DeployResponse
	err := e.Mgmt.Do(context.Background(), "POST", "/v1/deployments",
		mgmtapi.DeployRequest{TenantID: e.TenantID, Workload: workload, Bundle: MustTar(files), ContainerImages: built}, &resp)
	return resp.DeploymentID, err
}

// DeployFiles deploys already-built bundle files as workload.
func (e *Env) DeployFiles(files map[string][]byte, workload string) string {
	e.T.Helper()
	var resp mgmtapi.DeployResponse
	if err := e.Mgmt.Do(context.Background(), "POST", "/v1/deployments",
		mgmtapi.DeployRequest{TenantID: e.TenantID, Workload: workload, Bundle: MustTar(files)}, &resp); err != nil {
		e.T.Fatal(err)
	}
	return resp.DeploymentID
}

// WaitActive waits for workload to run depID and its entry node to be ready.
func (e *Env) WaitActive(workload, depID string, timeout time.Duration) hostd.ObjectStatus {
	e.T.Helper()
	deadline := time.Now().Add(timeout)
	for {
		st := e.Host.Status()
		var ws *hostd.WorkloadStatus
		for i := range st.Workloads {
			if st.Workloads[i].Workload == workload && st.Workloads[i].TenantID == e.TenantID {
				ws = &st.Workloads[i]
			}
		}
		if ws != nil && ws.Status == "failed" {
			e.T.Fatalf("deploy %s failed: %s", workload, ws.Error)
		}
		if ws != nil && ws.Status == "active" && ws.DeploymentID == depID {
			if o, ok := e.Host.Object(e.TenantID, workload, "", workload); ok && o.Status == "ready" {
				return o
			}
		}
		if time.Now().After(deadline) {
			e.T.Fatalf("workload %s not active after %v: %+v", workload, timeout, st.Workloads)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// WaitObject waits for an object's node to be ready.
func (e *Env) WaitObject(workload, class, name string, timeout time.Duration) hostd.ObjectStatus {
	e.T.Helper()
	o, err := e.WaitObjectErr(workload, class, name, timeout)
	if err != nil {
		e.T.Fatal(err)
	}
	return o
}

// WaitObjectErr is WaitObject returning an error.
func (e *Env) WaitObjectErr(workload, class, name string, timeout time.Duration) (hostd.ObjectStatus, error) {
	deadline := time.Now().Add(timeout)
	for {
		o, ok := e.Host.Object(e.TenantID, workload, class, name)
		if ok && o.Status == "ready" && o.IP != "" {
			return o, nil
		}
		if time.Now().After(deadline) {
			return o, fmt.Errorf("object %s/%s/%s not ready after %v: %+v", workload, class, name, timeout, o)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testSandbox applies $TW_TEST_SANDBOX (e.g. "auto": run a whole test
// suite with hostd's default sandbox) when a test doesn't pick one.
func testSandbox(s string) string {
	if s == "" {
		return os.Getenv("TW_TEST_SANDBOX")
	}
	return s
}
