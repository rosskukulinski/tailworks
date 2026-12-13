package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/hostdrun"
	"github.com/rosskukulinski/tailworks/internal/tsapi"
	"github.com/rosskukulinski/tailworks/mgmt"
	"github.com/rosskukulinski/tailworks/netd"
)

// tw up --join <file> (#744): this machine becomes a host only. The join
// file is the one `tw host add` wrote on the mgmt machine (#488: the
// single-use key, the registration secret, the host ID, mgmt's URL, the
// control URL and, on Headscale, key-tags-only). The supervisor runs the
// host agent alone, as the tw-hostd child of --separate-host does, on its
// own tag:tw-host node; no tw-mgmt, and no OAuth client or Headscale API
// key is read or asked for: the join key is the only credential. tw.json
// records the layout as mode "joined", so a later plain `tw up` (a reboot's
// service start, tw upgrade's restart) brings the same host back.

const upJoinUsage = "add this machine as a host only, with the join file tw host add <host-id> wrote on the mgmt machine: the host agent on its own " +
	mgmt.HostTag + " node, no mgmt and no OAuth client here. The file names the host ID, mgmt and the control server; it is consumed, and a later plain tw up restarts the same host"

// upJoinControlFlags are the tw up flags that only apply to a control
// plane; --join refuses each one given with a value other than its
// default (tw upgrade's restart passes --apply-policy=false).
var upJoinControlFlags = []string{
	"api-key-file",
	"apply-policy",
	"audit-max-age",
	"audit-max-records",
	"control",
	"control-url",
	"custody",
	"db",
	"db-file",
	"local-dev",
	"mgmt-authkey-file",
	"mgmt-hostname",
	"oauth-client-file",
	"separate-host",
	"setec-url",
	"tailnet",
	"tsapi-url",
	"warm-keys",
	"webhook-allow",
}

// joined reports whether this machine is a host joined to a remote mgmt.
func (c Config) joined() bool { return c.Mode == ModeJoined }

// superviseDirs are the dirs the supervisor creates (0700) before it
// starts anything. A joined host runs no mgmt, so it gets no <state>/mgmt
// (#1098): nothing there uses one, and an empty one looked like a store to
// tw upgrade's backup and rollback.
func superviseDirs(s *state) []string {
	ds := []string{s.runDir(), s.hostdRunDir()}
	if !s.Cfg.joined() {
		ds = append(ds, filepath.Join(s.Dir, "mgmt"))
	}
	return append(ds, filepath.Join(s.Dir, "hostd"), s.logDir())
}

// upJoinFile is what tw up --join reads from a join file.
type upJoinFile struct {
	hostID, mgmtURL, controlURL string
	keyTagsOnly                 bool
	raw                         []byte
}

// upJoinFileErr is the refusal for a join file tw up --join can't use.
func upJoinFileErr(path, why string) error {
	return fail("bad_request", "can't use the join file "+path+": "+why).
		withFix("on the mgmt machine: tw host add <host-id>   (writes <host-id>.join.env with the key, the host ID, mgmt's URL and the control server)",
			"copy that file here (0600), then: tw up --join <host-id>.join.env")
}

// readUpJoinFile reads and checks a join file: both secrets, and the host
// ID and mgmt URL a current `tw host add` writes (#488).
func readUpJoinFile(path string) (upJoinFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return upJoinFile{}, upJoinFileErr(path, "it does not exist")
		}
		return upJoinFile{}, upJoinFileErr(path, err.Error())
	}
	var missing []string
	for _, k := range []string{"TS_AUTHKEY", "TW_REGISTRATION_SECRET", hostdrun.JoinEnvHostID, hostdrun.JoinEnvMgmtURL} {
		if v, err := tsapi.LoadEnvFile(path, k); err != nil || v == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return upJoinFile{}, upJoinFileErr(path, "it lacks "+strings.Join(missing, ", ")+" (an older tw host add, or not a join file)")
	}
	js := hostdrun.ReadJoinSettings(path)
	if !strings.HasPrefix(js.MgmtURL, "http://") && !strings.HasPrefix(js.MgmtURL, "https://") {
		return upJoinFile{}, upJoinFileErr(path, hostdrun.JoinEnvMgmtURL+" is not an http(s) URL")
	}
	return upJoinFile{hostID: js.HostID, mgmtURL: js.MgmtURL, controlURL: js.ControlURL, keyTagsOnly: js.KeyTagsOnly, raw: b}, nil
}

// upJoinRefuseFlags refuses the control-plane flags (and a --host-id
// other than the joined one: the ID comes from the join file).
func upJoinRefuseFlags(fs *flag.FlagSet, hostID string) error {
	for _, n := range upJoinControlFlags {
		fl := fs.Lookup(n)
		if fl == nil || !flagGiven(fs, n) || fl.Value.String() == fl.DefValue {
			continue
		}
		return fail("bad_request", "--"+n+" applies to a control plane only, not to tw up --join (a host joined to a mgmt on another machine)").
			withFix("drop --"+n, "run it on the mgmt machine, or use another --state-dir for a control plane")
	}
	if flagGiven(fs, "host-id") && hostID != "" && fs.Lookup("host-id").Value.String() != hostID {
		return fail("bad_request", "--host-id "+fs.Lookup("host-id").Value.String()+": this host's ID is "+hostID+", from the join file").
			withFix("drop --host-id", "for another ID: tw host add <host-id> on the mgmt machine, then tw up --join <that file> with another --state-dir")
	}
	return nil
}

// upJoin is tw up on a joined host: --join given, or a state dir that is
// one. done is false for a control-plane tw up (cmdUp carries on).
func upJoin(f *flags, joinFile string, retention retentionFlags, workerInet *string, doBucketF doBucketFlags) (done bool, err error) {
	s, err := openState(*f.stateDir)
	if err != nil {
		return true, err
	}
	if joinFile == "" && !s.Cfg.joined() {
		return false, nil
	}
	return true, upJoined(f, s, joinFile, retention, workerInet, doBucketF)
}

func upJoined(f *flags, s *state, joinFile string, retention retentionFlags, workerInet *string, doBucketF doBucketFlags) error {
	fs := f.FlagSet
	if err := upJoinRefuseFlags(fs, s.Cfg.HostID); err != nil {
		return err
	}
	wasJoined := s.Cfg.joined()
	nodeState := isFile(filepath.Join(s.hostTsnetDir(), "tailscaled.state"))
	switch {
	case s.configured() && !wasJoined:
		return fail("state_conflict", s.Dir+" holds a control plane (mode "+s.Cfg.modeLabel()+"); tw up --join makes a state dir a host only").
			withFix("use another --state-dir for the joined host", "or tw down --purge, remove "+s.Dir+", then tw up --join again")
	case s.Link != nil && !s.configured():
		return fail("state_conflict", s.Dir+" is linked to "+s.Link.Endpoint+" (tw link)").
			withFix("use another --state-dir for the joined host", "or tw link --unlink first")
	case joinFile != "" && wasJoined && nodeState:
		return fail("state_conflict", s.Dir+" already runs host "+s.Cfg.HostID+", joined to "+s.Cfg.JoinMgmtURL).
			withFix("tw up   (restarts it; no --join needed)", "or use another --state-dir for another host")
	case joinFile == "" && !nodeState && !isFile(s.hostJoinFile()):
		return fail("bad_request", "host "+s.Cfg.HostID+" never finished joining and its join file is gone").
			withFix("on the mgmt machine: tw host rm "+s.Cfg.HostID+" --force, then tw host add "+s.Cfg.HostID, "then here: tw up --join "+s.Cfg.HostID+".join.env")
	}
	var jf upJoinFile
	var err error
	if joinFile != "" {
		joinFile, _ = filepath.Abs(joinFile)
		if jf, err = readUpJoinFile(joinFile); err != nil {
			return err
		}
		if err := upJoinRefuseFlags(fs, jf.hostID); err != nil {
			return err
		}
	}
	if wasJoined {
		keepSavedUpFlags(fs, s.Cfg) // up_saved.go: the host's settings, as on any restart
	} else {
		s.Cfg = Config{CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	}
	if joinFile != "" {
		s.Cfg.HostID, s.Cfg.JoinMgmtURL, s.Cfg.JoinKeyTagsOnly = jf.hostID, jf.mgmtURL, jf.keyTagsOnly
		s.Cfg.ControlURL = cmpOr(jf.controlURL, prodControl)
	}
	s.Cfg.Mode = ModeJoined
	if err := upJoinHostFlags(fs, &s.Cfg, retention, *workerInet, doBucketF); err != nil {
		return err
	}
	wd, err := findWorkerd(fs.Lookup("workerd").Value.String())
	if err != nil {
		return err
	}
	out := io.Writer(os.Stdout)
	if *f.json {
		out = os.Stderr
	}
	if err := upPreflight(wd, out); err != nil { // up_preflight.go
		return err
	}
	if _, err := findBin("tw-hostd"); err != nil {
		return err
	}
	if err := checkUpLayout(s, "", ""); err != nil { // sandbox_layout.go
		return err
	}
	s.Cfg.Workerd = wd
	s.Cfg.defaultTuning()                   // up_tuning.go
	s.Cfg.InstallPrefix = upInstallPrefix() // upgrade_prefix.go
	service, err := upJoinService(fs, s, wasJoined, isDefaultStateDir(s.Dir, *f.stateDir))
	if err != nil {
		return err
	}
	t0 := time.Now()
	if joinFile != "" {
		// The key goes beside hostd's state (0600 in a 0700 dir), where the
		// supervisor's host agent reads it and deletes it after the join.
		if err := os.MkdirAll(filepath.Dir(s.hostJoinFile()), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(s.hostJoinFile(), jf.raw, 0o600); err != nil {
			return err
		}
	}
	if err := s.save(); err != nil {
		return err
	}
	res := upResult{StateDir: s.Dir, HostID: s.Cfg.HostID, Mode: ModeJoined, Timings: map[string]float64{}, UnsafeFlags: unsafeFlags(s.Cfg)}
	if err := upJoinLaunch(s, service, &res); err != nil {
		return err
	}
	if err := upJoinWait(s, !nodeState, !wasJoined); err != nil {
		return err
	}
	if joinFile != "" {
		os.Remove(joinFile) // consumed: its key joined this host's node
	}
	res.Timings["host_ready"] = ms(time.Since(t0))
	res.Timings["total"] = res.Timings["host_ready"]
	jr := upJoinResult{upResult: res, JoinedTo: s.Cfg.JoinMgmtURL}
	emit(f, jr, func() {
		started := "already running"
		if res.Started {
			started = "started"
		}
		fmt.Printf("tw up · host only, joined to %s · control %s\n", s.Cfg.JoinMgmtURL, s.Cfg.ControlURL)
		fmt.Printf("✓ host     %s %s · own node %s (%s) · %s\n", s.Cfg.HostID, started, mgmt.HostNodeName(s.Cfg.HostID), mgmt.HostTag, tierLine(s))
		printSavedFlags(s.Cfg, s.Dir, 9, nil) // up_unsafe.go
		if res.Service != "" {
			fmt.Printf("✓ service  %s %s (starts at login; `tw down --service` removes it)\n", serviceKind(), res.Service)
			if res.LingerHint != "" {
				fmt.Printf("› linger   %s\n", res.LingerHint)
			}
			if res.SleepHint != "" {
				fmt.Printf("› sleep    %s\n", res.SleepHint)
			}
		}
		fmt.Printf("ready in %.1fs · `tw host ls` on a machine linked to mgmt lists it; deploys are placed here by mgmt\n", res.Timings["total"]/1000)
	})
	return nil
}

// upJoinResult is tw up --json on a joined host: tw up's result (mode
// "joined", no tenant or mint mode here) and mgmt's URL.
type upJoinResult struct {
	upResult
	JoinedTo string `json:"joinedTo"`
}

// upJoinHostFlags saves the host-side tw up flags in c.
func upJoinHostFlags(fs *flag.FlagSet, c *Config, retention retentionFlags, workerInet string, doBucketF doBucketFlags) error {
	str := func(n string) string { return fs.Lookup(n).Value.String() }
	boolean := func(n string) bool { b, _ := strconv.ParseBool(str(n)); return b }
	c.HostnamePrefix = str("hostname-prefix")
	c.Ephemeral = boolean("ephemeral")
	c.InsecureSharedHost = boolean("insecure-shared-host")
	c.AllowExperimentalFlags = boolean("allow-experimental-flags")
	c.AllowSiblingEgress = boolean("allow-sibling-egress")
	c.PortMapping = boolean("port-mapping")
	pool, err := strconv.Atoi(str("pool-nodes"))
	if err != nil || pool < 0 {
		return fail("bad_request", "--pool-nodes must be ≥ 0")
	}
	c.PoolNodes = &pool
	if err := retention.save(c); err != nil { // up_retention.go: request records only (the audit flags are refused)
		return err
	}
	if err := saveWorkerInternet(c, workerInet); err != nil {
		return err
	}
	return doBucketF.save(c)
}

// upJoinService is tw up's --service rule: on by default for a new
// default state dir where a user service manager exists; a state dir
// already set up keeps how it runs.
func upJoinService(fs *flag.FlagSet, s *state, wasJoined, defaultDir bool) (bool, error) {
	service, _ := strconv.ParseBool(fs.Lookup("service").Value.String())
	if !flagGiven(fs, "service") {
		if wasJoined {
			service, _ = serviceOf(s)
		} else {
			service = defaultDir && serviceAvailable() == nil && npmServiceErr() == nil // npm_install.go
		}
	}
	if service {
		if err := serviceAvailable(); err != nil {
			return false, err
		}
	}
	return service, nil
}

// upJoinLaunch starts the supervisor: as the login service, or in the
// background (tw up's launch).
func upJoinLaunch(s *state, service bool, res *upResult) error {
	if service {
		was := s.supervisorAlive()
		changed, err := installService(s)
		if err != nil {
			return err
		}
		res.Started = !was || changed
		res.Service, res.LingerHint, res.SleepHint = serviceUnitPath(), lingerHint(), sleepHint()
		return nil
	}
	if inst, act := serviceOf(s); inst && act {
		return fail("service_running", "tw runs as the "+serviceKind()+" "+serviceUnit+" (installed by tw up --service)").
			withFix("tw up --service … to change its settings", serviceRestartHint(), "tw down --service to remove it")
	}
	if s.supervisorAlive() {
		return nil
	}
	if err := startSupervisor(s); err != nil {
		return err
	}
	res.Started = true
	return nil
}

// upJoinWait waits for the host agent: joined (on the first start), mgmt
// reached over the tailnet, registered and answering on its socket. A
// join that fails is stopped (joining), so a service doesn't retry a join
// that can't succeed; on the state dir's first tw up its service is
// removed (firstUp).
func upJoinWait(s *state, joining, firstUp bool) error {
	for t0 := time.Now(); ; {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := s.hostd().Do(ctx, "GET", "/v1/status", nil, nil)
		cancel()
		if err == nil {
			return nil
		}
		if time.Since(t0) > 3*time.Minute || !s.supervisorAlive() {
			if joining {
				stopFailedStart(s, firstUp) // up_mgmtjoin.go
			}
			return fail("host_unavailable", "the host agent did not join mgmt "+s.Cfg.JoinMgmtURL, "log: "+s.log("hostd"), lastLogLine(s.log("hostd"))).
				withFix("tw logs --component hostd",
					"a key is single use and expires: tw host rm "+s.Cfg.HostID+" --force and tw host add "+s.Cfg.HostID+" on the mgmt machine, then tw up --join <new file>")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// lastLogLine is a log file's last line ("" when it can't be read).
func lastLogLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	ls := lastLinesOf(netd.Redact(string(b)), 1)
	if len(ls) == 0 {
		return ""
	}
	return ls[0]
}

// errJoinedHost is requireUp on a joined host: mgmt is elsewhere.
func errJoinedHost(s *state) error {
	return fail("joined_host", s.Dir+" is a host joined to mgmt "+s.Cfg.JoinMgmtURL+": mgmt's commands run where mgmt is, or on a linked machine").
		withFix("tw link <mgmt's node name>   (with another --state-dir on this machine, or from your laptop)",
			"on this host: tw status, tw doctor, tw logs --component hostd, tw down, tw upgrade")
}
