package hostdrun

import (
	"flag"
	"path/filepath"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/hostd/image"
	"github.com/rosskukulinski/tailworks/hostd/r2"
	"github.com/rosskukulinski/tailworks/internal/flagsections"
	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/netd"
)

// Flags are tw-hostd's command-line flags (#489). They are registered here,
// not in cmd/tw-hostd, so one FlagSet defines and validates them wherever
// they are given. -help lists them in sections (Sections).
type Flags struct {
	// Sections is the FlagSet's sectioned usage; callers registering more
	// flags (deprecated ones) can hide them.
	Sections *flagsections.Sections
	// LogLevel is -log-level: debug | info | warn | error.
	LogLevel string

	o            Options
	sandboxDeny  string
	publicImages string
	vmSnapshot   bool
	r2           r2.Flags
	dob          dobucket.Flags
}

// flagsMgmtDeviceDeleteDelay is mgmt.DefaultDeviceDeleteDelay, spelled out
// for -kill-tombstone's help so tw-hostd doesn't link mgmt
// (TestFlagsTimingHint keeps them equal).
const flagsMgmtDeviceDeleteDelay = "8s"

// RegisterFlags registers tw-hostd's flags on fs and makes their sections
// fs's usage. home is the user's home directory (path defaults).
func RegisterFlags(fs *flag.FlagSet, home string) *Flags {
	f := &Flags{Sections: flagsections.New(fs)}
	o := &f.o
	sec := f.Sections

	sec.Section("Identity and topology")
	fs.StringVar(&o.MgmtAddr, "mgmt", "", "tw-mgmt address: http(s)://tw-mgmt.<tailnet> over this host's node (default: the join file's, else the one saved at the join), or unix:///path with -local-dev")
	fs.StringVar(&o.JoinTokenFile, "join-token-file", "", "the join file tw host add wrote: the single-use join key (TS_AUTHKEY=…), the registration secret, and the host ID, mgmt URL and control URL (flags win; kept beside the node state after the join); waited for when the node has no state yet. Deleted after use")
	fs.StringVar(&o.HostID, "host-id", "", "this host's ID (default: the join file's, else the one saved at the join, else hostname)")
	fs.StringVar(&o.DataDir, "data-dir", filepath.Join(home, ".tailworks", "hostd"), "node state, DO storage, objects.json")
	fs.StringVar(&o.RunDir, "run-dir", "", "sockets and generated configs (short path; default a new /tmp dir)")
	fs.StringVar(&o.TSNetDir, "tsnet-dir", "", "state of this host's own tailnet node (default <data-dir>/tsnet)")
	fs.StringVar(&o.TSNetControlURL, "tsnet-control-url", "", "operator tailnet control URL for this host's node (default: the join file's, else the one saved at the join, else Tailscale's for a node that hasn't joined yet)")
	fs.BoolVar(&o.TSNetKeyTagsOnly, "tsnet-key-tags-only", false, "the host's node advertises no tags; its join key carries tag:tw-host (required on Headscale, ADR-015)")
	fs.IntVar(&o.PushPort, "push-port", DefaultPushPort, "port on this host's node where mgmt pushes kills and assignment changes")
	fs.IntVar(&o.MetricsPort, "metrics-port", obs.DefaultMetricsPort, "port on this host's node serving GET /metrics (Prometheus; who may scrape is a tailnet policy grant); 0 = off")
	fs.BoolVar(&o.PortMapping, "port-mapping", false, "use UPnP/NAT-PMP/PCP for this host's tailnet nodes (off by default: it adds ~250 ms to every new object node's join and has every node ask the router for a mapping; turn on for hosts behind hard NATs that need router-assisted direct paths)")
	fs.StringVar(&o.HostnamePrefix, "hostname-prefix", "", "prefix for every node hostname")
	fs.IntVar(&o.CapacityNodes, "capacity-nodes", 0, "advertised node capacity (0: derived from RAM, see docs/limits.md)")
	fs.IntVar(&o.PoolNodes, "pool-nodes", DefaultPoolNodes, "pre-joined nodes to keep per hot class (one with a create here in the last hour): a create takes one and renames it (~0.2 s) instead of joining a new node; each is a device; 0 = off")
	fs.DurationVar(&o.PathEvery, "path-every", hostd.DefaultPathEvery, "smart placement: measure and report tailnet paths to assignments' placement targets this often (negative disables)")
	fs.DurationVar(&o.RequestLogMaxAge, "request-log-max-age", 0, "also drop request records (tw logs --source requests) older than this, e.g. 168h; 0 = keep them until the size rotation does (the default)")
	fs.BoolVar(&o.SelfUpgrade, "self-upgrade", false, "let tw-mgmt's upgrade runs install a new release here and restart this host (exits with status 75 after installing; run under a service manager that restarts it, e.g. systemd Restart=always). It upgrades the install.sh prefix this tw-hostd runs from")
	fs.StringVar(&f.LogLevel, "log-level", "info", "debug|info|warn|error")

	sec.Section("Timing")
	fs.DurationVar(&o.Heartbeat, "heartbeat", hostd.DefaultHeartbeat, "heartbeat / assignment poll period")
	fs.DurationVar(&o.FenceAfter, "fence-after", hostd.DefaultFenceAfter, "stop serving stateful workloads after this long without a successful heartbeat (≤ 40 s, below mgmt's 45 s lease; negative disables)")
	fs.DurationVar(&o.KillTombstone, "kill-tombstone", hostd.DefaultKillTombstone, "keep killed nodes answering new connections with object_killed this long; keep it above tw-mgmt's -device-delete-delay ("+flagsMgmtDeviceDeleteDelay+" by default), or the tombstone stops answering once the device is deleted")
	fs.DurationVar(&o.QueueVisibility, "queue-visibility", hostd.DefaultQueueVisibility, "queues: how long a claimed batch stays hidden in mgmt (extended while queue() runs); bounds how soon a crashed consumer's batch is delivered again")

	sec.Section("Security")
	fs.StringVar(&o.Sandbox, "sandbox", "auto", "process-tier workerd/Node sandbox: auto (seatbelt on macOS, landlock on Linux) | seatbelt | seatbelt-legacy (macOS: the previous files-only profile, kept for one release) | landlock | none")
	fs.BoolVar(&o.InsecureSharedHost, "insecure-shared-host", false, "without a process sandbox, still run process-tier workloads of more than one tenant (tenants are NOT isolated from each other)")
	fs.StringVar(&f.sandboxDeny, "sandbox-deny", "", "comma-separated extra paths no workerd may read, write or connect to (tw up: its state and run dirs)")
	fs.BoolVar(&o.AllowExperimentalFlags, "allow-experimental-flags", false, "let deployments set compatibility flags workerd marks experimental (unsafe_module, rtti_api, precise_timers, …; refused by default, docs/COMPAT.md#experimental-flags); advertised to placement as the experimental-flags feature")

	sec.Section("Process tier")
	fs.StringVar(&o.Workerd, "workerd", "", "workerd binary (default: $TW_WORKERD, ~/.tailworks/bin/workerd, or PATH)")
	fs.StringVar(&o.NodeBin, "node", "", "Node process tier (runtime \"node\"): node binary (default: $TW_NODE, or node on PATH)")
	fs.IntVar(&o.WorkerdHeapMiB, "workerd-heap-mib", hostd.DefaultWorkerdHeapMiB, "process tier: cap each V8 isolate's heap in a workerd (the Worker, each Durable Object class) at this many MiB; past it V8 aborts that workload's workerd and it restarts (-1 = no cap)")
	fs.IntVar(&o.NodeHeapMiB, "node-heap-mib", hostd.DefaultNodeHeapMiB, "Node tier: the app's --max-old-space-size in MiB, unless node.args or NODE_OPTIONS set one (-1 = no cap)")
	fs.StringVar(&o.PyodideDir, "pyodide-dir", "", "Python Workers: the pinned Pyodide bundles workerd reads, read-only (default <data-dir>/pyodide; fetched on the first Python deployment, or copied there on an offline host: docs/python.md#offline-hosts)")
	fs.StringVar(&o.WorkerInternet, "worker-internet", "direct", "Workers: how fetch() reaches internet hosts (subject to each workload's tailnet.egress.internet): "+InternetModeHelp)
	fs.IntVar(&o.InternetFlowRate, "internet-flow-rate", netd.DefaultInternetFlowRate, "Workers, Durable Objects and Node apps: new internet flows (fetch() connections, connect() sockets) one workload may open per second, sustained, with bursts of 5x; over it new flows are refused with internet_flow_limit, counted and audited once per episode (docs/limits.md#requests); -1 = no cap")

	sec.Section("microVM tier")
	fs.IntVar(&o.VM.VolumeMiB, "vm-volume-mib", 1024, "microVM tier: size of new DO volumes (sparse)")
	fs.IntVar(&o.VM.MemMiB, "vm-mem-mib", 512, "microVM tier: guest memory")
	fs.IntVar(&o.VM.VCPUs, "vm-vcpus", 2, "microVM tier: guest vCPUs")
	fs.StringVar(&o.VM.HugePages, "vm-hugepages", "auto", "microVM tier: back guest RAM with 2 MiB pages: auto | on | off")
	fs.BoolVar(&o.VM.Rosetta, "vm-rosetta", false, "microVM tier on macOS (Apple silicon): share Rosetta for Linux into guests so x86_64 binaries run")
	fs.BoolVar(&f.vmSnapshot, "vm-snapshot", true, "microVM tier: when the warm pool is empty, restore a VM from a base snapshot of a warm VM without tenant code or keys (private, lazily loaded guest memory) instead of booting one (ADR-030; Durable Object VMs only, containers cold-boot)")
	fs.BoolVar(&o.VM.SnapRefill, "vm-snapshot-refill", false, "microVM tier: also refill the warm pool by restoring the base snapshot (faster refills, slower claims) instead of booting")
	fs.DurationVar(&o.VM.Rotate, "vm-snapshot-rotate", time.Hour, "microVM tier: rebuild the base snapshot this often (and at every start); idle pool VMs restored from the old base are discarded; < 0 = never")
	fs.IntVar(&o.VM.Pool, "vm-pool", 0, "microVM tier: warm pool size (pre-booted VMs without tenant code; single use; Durable Object VMs only, containers cold-boot): 0 = auto (≤ 2, within the huge-page reservation), -1 = off")

	sec.Section("Containers")
	fs.BoolVar(&o.NoContainers, "no-containers", false, "don't offer containers (ctx.container) even with a microVM backend")
	fs.StringVar(&o.ContainerImageDir, "container-image-dir", "", "containers: dir of image tarballs with an images.json index (tests and hosts without a registry; deployments with pinned images pull from mgmt's registry instead)")
	fs.StringVar(&f.publicImages, "container-public-images", "", "containers: comma-separated image refs cached once for all tenants (public bases; -container-image-dir only: pinned images take their scope from the pin)")
	fs.Int64Var(&o.ContainerImageMaxMiB, "container-image-max-mib", image.DefaultMaxImageBytes>>20, "containers: cap on one image's uncompressed layers while converting it (also 128 layers, 1 Mi entries); an image over it fails to convert")
	fs.Int64Var(&o.ContainerImageCacheMaxMiB, "container-image-cache-max-mib", DefaultImageCacheMiB, "containers: cap on the converted image cache (<data-dir>/images); past it the least recently used images not in use are removed (images in use stay, even past it; 0 = no cap)")
	fs.DurationVar(&o.ContainerIdle, "container-idle", hostd.DefaultContainerIdle, "containers: default inactivity timeout (setInactivityTimeout overrides, ≤ 6 h)")
	fs.DurationVar(&o.ContainerMaxLife, "container-max-lifetime", hostd.DefaultContainerMaxLife, "containers: hard max lifetime of a container")
	fs.DurationVar(&o.ContainerGrace, "container-stop-grace", hostd.DefaultContainerGrace, "containers: cap on destroy()'s SIGTERM → SIGKILL grace")
	fs.IntVar(&o.ContainerMax, "container-max", 0, "containers: max running on this host (0 = unlimited)")
	fs.IntVar(&o.ContainerMemMiB, "container-mem-mib", 0, "containers: max total guest memory on this host (0 = unlimited)")
	fs.Float64Var(&o.ContainerVCPU, "container-vcpu", 0, "containers: max total vCPU on this host (0 = unlimited)")
	fs.StringVar(&o.ContainerInternet, "container-internet", "direct", "containers: how start({enableInternet}) reaches a workload's egress.internet hosts: "+InternetModeHelp)

	sec.Section("Public routes")
	fs.StringVar(&o.GeoIPDB, "geoip-db", "", "public (Funnel) requests: an IP geolocation database you supply (MaxMind DB format, GeoIP2-City shape: DB-IP City Lite, IPinfo Lite, GeoLite2-City) for their request.cf country, city, latitude, …; credit its vendor where you show the data (docs/public-ingress.md#geolocation-for-public-requests). Empty or \"off\" = none")

	sec.Section("R2 backend")
	f.r2.Register(fs) // ADR-036

	sec.Section("Replicated Durable Object storage")
	f.dob.Register(fs) // hostd/docluster.go

	sec.Section("Development and test")
	fs.BoolVar(&o.LocalDev, "local-dev", false, "talk to mgmt over its unix socket with the per-host token instead of this host's own tailnet node (tw dev, hermetic tests)")
	fs.StringVar(&o.MgmtTokenFile, "mgmt-token-file", filepath.Join(home, ".tailworks", "hostd", "mgmt.token"), "-local-dev: per-host token file minted by tw-mgmt (sent as Tw-Host-Token on the unix socket; \"\" = none)")
	fs.BoolVar(&o.Ephemeral, "ephemeral", false, "join nodes as ephemeral (dev/test)")
	fs.StringVar(&o.ControlURL, "control-url", "", "override every tenant's control URL (testing)")
	fs.BoolVar(&o.AllowSiblingEgress, "allow-sibling-egress", false, "dial other objects hosted here over WireGuard (a hairpin) instead of netd's in-process hop (tests)")
	fs.StringVar(&o.TestPublicListenDir, "test-public-listen-dir", "", "with -local-dev (hermetic tests): serve public nodes on loopback instead of Funnel, writing each listener's address to <dir>/<node>.addr")
	fs.BoolVar(&o.TSNetLogs, "tsnet-logs", false, "forward tsnet logs at debug level")
	return f
}

// Options returns the parsed flags as Options (call it after fs.Parse).
// getenv supplies the R2 and Durable Object bucket credentials. Log,
// Restart and InstallPrefix are left to the caller.
func (f *Flags) Options(getenv func(string) string) (Options, error) {
	o := f.o
	var err error
	if o.R2, err = f.r2.Open(o.DataDir, getenv); err != nil {
		return Options{}, err
	}
	o.R2GC = f.r2.GCOptions() // hostd/r2/gc.go
	if o.DOBucket, err = f.dob.Open(getenv); err != nil {
		return Options{}, err
	}
	o.SandboxDeny = SplitList(f.sandboxDeny)
	o.ContainerPublicImages = SplitList(f.publicImages)
	o.VM.NoSnapshot = !f.vmSnapshot
	return o, nil
}
