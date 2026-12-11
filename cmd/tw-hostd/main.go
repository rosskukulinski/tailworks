// tw-hostd is the tailworks host agent (process tier): it registers with
// tw-mgmt, heartbeats, pulls assignments, and runs each deployment as one
// supervised workerd process with per-object tailnet nodes (netd library).
//
//	tw-hostd -mgmt unix:///Users/me/.tailworks/run/mgmt.sock -host-id h1 -data-dir ~/.tailworks/hostd
//
// The push API (mgmt → hostd) and the operator's status live on
// <run-dir>/hostd.sock:
//
//	POST /v1/push/kill {objectID, reason}   POST /v1/push/assignments   GET /v1/status
//
// This host's own tailnet node serves the two pushes only, on -push-port,
// and only to mgmt's node (WhoIs: tag:tw-mgmt, pinned to the node -mgmt
// resolves to).
//
// The agent itself is internal/hostdrun; this binary parses the flags. The
// single-process `tw up` runs the same runtime embedded in mgmt's process.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/rosskukulinski/tailworks/internal/version"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rosskukulinski/tailworks/internal/hostdrun"
	"github.com/rosskukulinski/tailworks/internal/npminstall"
	"github.com/rosskukulinski/tailworks/internal/tsapi"
	"github.com/rosskukulinski/tailworks/netd"
	"tailscale.com/tsnet"
)

func main() {
	if version.Asked(os.Args) {
		fmt.Println(version.String("tw-hostd"))
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "tw-hostd:", netd.Redact(err.Error()))
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "join" {
		return runJoin(os.Args[2:])
	}
	home, _ := os.UserHomeDir()
	flags := hostdrun.RegisterFlags(flag.CommandLine, home)       // internal/hostdrun/flags.go
	dep := hostdDeprecatedFlags(flag.CommandLine, flags.Sections) // deprecated.go
	flag.Parse()
	o, err := flags.Options(os.Getenv)
	if err != nil {
		return err
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(flags.LogLevel)); err != nil {
		return err
	}
	log := slog.New(netd.NewRedactingHandler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))
	if err := dep.check(flag.CommandLine, log); err != nil {
		return err
	}
	o.VM = hostdVMEnv(o.VM, os.Getenv) // vmenv.go
	o.Log = log
	restart := make(chan struct{}, 1)
	if o.SelfUpgrade {
		o.InstallPrefix = installPrefix()
		if in, npm := npminstall.Self(); npm && o.InstallPrefix == "" {
			return fmt.Errorf("-self-upgrade: this tw-hostd was installed by npm (%s in %s), which owns that directory: upgrade it with %s instead", in.Package, in.Dir, npminstall.UpgradeCommand)
		}
		if o.InstallPrefix == "" {
			return fmt.Errorf("-self-upgrade: this tw-hostd doesn't run from an install.sh prefix (no share/tailworks and VERSION next to its bin/): reinstall it with install.sh, or run it without -self-upgrade")
		}
		o.Restart = func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		}
	}
	rt, err := hostdrun.New(context.Background(), o)
	if err != nil {
		return err
	}
	if err := rt.Start(context.Background()); err != nil {
		rt.Close()
		return err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
	case <-restart:
		log.Info("restarting into the upgraded release (node state kept for rejoin)")
		rt.Close()
		os.Exit(ExitRestart)
	}
	log.Info("shutting down (node state kept for rejoin)")
	return rt.Close()
}

// ExitRestart is the exit status after a self-upgrade installed a new
// release (EX_TEMPFAIL): the service manager starts the new binary.
const ExitRestart = 75

// installPrefix is the install.sh prefix this binary runs from
// (<prefix>/bin/tw-hostd with <prefix>/share/tailworks and <prefix>/VERSION),
// or "".
func installPrefix() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	p := filepath.Dir(filepath.Dir(exe))
	if _, npm := npminstall.At(p); npm { // an npm platform package: npm owns it
		return ""
	}
	for _, f := range []string{"VERSION", filepath.Join("share", "tailworks")} {
		if _, err := os.Stat(filepath.Join(p, f)); err != nil {
			return ""
		}
	}
	return p
}

// runJoin is `tw-hostd join --token-file <file> [--token <key>] --control-url … --tsnet-dir …`:
// join the operator tailnet once with the single-use key `tw host add`
// minted, save the node state and exit. The service then starts without a key.
func runJoin(args []string) error {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("tw-hostd join", flag.ContinueOnError)
	hostID := fs.String("host-id", "", "this host's ID (default: the token file's TW_HOST_ID, else hostname)")
	dataDir := fs.String("data-dir", filepath.Join(home, ".tailworks", "hostd"), "hostd state (the node state goes to <data-dir>/tsnet)")
	tsDir := fs.String("tsnet-dir", "", "node state dir (default <data-dir>/tsnet)")
	control := fs.String("control-url", "https://controlplane.tailscale.com", "operator tailnet control URL (default: the join file's TW_TSNET_CONTROL_URL, else Tailscale's)")
	tokenFile := fs.String("token-file", "", "TS_AUTHKEY=… file with the join key (tw host add --json > …)")
	token := fs.String("token", "", "the join key itself (prefer --token-file; argv is visible to other users)")
	keyTags := fs.Bool("key-tags-only", false, "advertise no tags; the join key carries tag:tw-host (required on Headscale, ADR-015)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// #488: the join file names the host ID, control URL and key-tags-only
	// (a flag still wins); they are kept beside the node state after the join.
	js := hostdrun.ReadJoinSettings(*tokenFile)
	controlGiven := false
	fs.Visit(func(f *flag.Flag) { controlGiven = controlGiven || f.Name == "control-url" })
	if !controlGiven && js.ControlURL != "" {
		*control = js.ControlURL
	}
	*keyTags = *keyTags || js.KeyTagsOnly
	if *hostID == "" {
		*hostID = js.HostID
	}
	if *hostID == "" {
		h, _ := os.Hostname()
		*hostID = h
	}
	if *tsDir == "" {
		*tsDir = filepath.Join(*dataDir, "tsnet")
	}
	key := *token
	if *tokenFile != "" {
		k, err := tsapi.LoadEnvFile(*tokenFile, "TS_AUTHKEY")
		if err != nil {
			return err
		}
		key = k
	}
	if key == "" {
		return errors.New("tw-hostd join needs --token-file or --token")
	}
	if err := os.MkdirAll(*tsDir, 0o700); err != nil {
		return err
	}
	ts := &tsnet.Server{Hostname: hostdrun.HostNodeName(*hostID), Dir: *tsDir, ControlURL: *control, AdvertiseTags: []string{hostdrun.HostTag}, AuthKey: key,
		Logf: func(string, ...any) {}, UserLogf: func(string, ...any) {}}
	if *keyTags {
		ts.AdvertiseTags = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	st, err := ts.Up(ctx)
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	ts.Close()
	if *tokenFile != "" {
		// M1: keep the registration secret for the first registration;
		// the join key itself is single use.
		hostdrun.PersistRegistrationSecret(*tokenFile, *tsDir)
		if err := hostdrun.SaveJoinSettings(*tsDir, hostdrun.JoinSettings{HostID: *hostID, MgmtURL: js.MgmtURL, ControlURL: *control, KeyTagsOnly: *keyTags}); err != nil {
			fmt.Fprintf(os.Stderr, "tw-hostd join: could not save the join settings beside the node state: %v (pass -host-id, -mgmt and -tsnet-control-url to tw-hostd)\n", err)
		}
		os.Remove(*tokenFile)
	}
	fmt.Printf("joined as %s (%s); node state in %s. Start tw-hostd without a key now (it reads the saved settings; -mgmt if the join file named none).\n", strings.TrimSuffix(st.Self.DNSName, "."), st.TailscaleIPs, *tsDir)
	return nil
}
