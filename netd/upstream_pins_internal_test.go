package netd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tailscale.com/envknob"
	"tailscale.com/health"
	"tailscale.com/ipn"
)

// TestUpstreamStringsPinned pins the tailscale.com strings netd matches or
// sets by name, which the compiler can't check (#912): a tailscale.com bump
// that changes one fails here, naming the netd code to update, instead of
// as a rejoin that hangs (TestRejoinExpiredStillLoggedInRemints) or a join
// that quietly waits on the port-map probe again.
func TestUpstreamStringsPinned(t *testing.T) {
	// 1. The login-state health warning (rejoin.go, loginRejectedNotify):
	// its code and error argument keep their LocalAPI names, and the
	// warning's text carries the error, so the argument is where control's
	// login error lives.
	if got := string(health.LoginStateWarnable.Code); got != "login-state" {
		t.Errorf("health.LoginStateWarnable.Code = %q, want login-state", got)
	}
	if got := string(health.ArgError); got != "error" {
		t.Errorf("health.ArgError = %q, want error", got)
	}
	if text := health.LoginStateWarnable.Text(health.Args{health.ArgError: "the-login-error"}); !strings.Contains(text, "the-login-error") {
		t.Errorf("the login-state warning's text %q no longer carries its error argument", text)
	}

	// 2. netd's matcher on control's expired-key error, worded as
	// control/controlclient words it (direct.go); never on a network error,
	// so a host that restarts while control is unreachable keeps its nodes.
	warn := func(e string) *health.State {
		return &health.State{Warnings: map[health.WarnableCode]health.UnhealthyState{
			health.LoginStateWarnable.Code: {WarnableCode: health.LoginStateWarnable.Code, Args: health.Args{health.ArgError: e}},
		}}
	}
	if !nodeKeyExpired(warn("weird: regen=true but server says NodeKeyExpired: [AbCd1]")) {
		t.Error("nodeKeyExpired: control's NodeKeyExpired login error not recognised")
	}
	if nodeKeyExpired(warn(`Get "https://control.example/key": dial tcp: connection refused`)) {
		t.Error("nodeKeyExpired: a network error counted as an expired key")
	}
	if nodeKeyExpired(&health.State{}) || loginRejectedNotify(&ipn.Notify{}) {
		t.Error("an empty health state counted as a rejected login")
	}

	// 3. DisablePortMapping sets the envknob net/portmapper reads.
	DisablePortMapping()
	if !envknob.Bool("TS_DISABLE_PORTMAPPER") {
		t.Error("DisablePortMapping did not set TS_DISABLE_PORTMAPPER")
	}

	// 4. And upstream still produces, or reads, exactly those strings: its
	// source, at the version go.mod pins.
	src := tailscaleSource(t)
	for _, p := range []struct{ file, want, netd string }{
		{"control/controlclient/direct.go", "server says NodeKeyExpired", "rejoin.go loginRejectedNotify matches \"NodeKeyExpired\" in the login-state warning's error"},
		{"net/portmapper/portmapper.go", `envknob.RegisterBool("TS_DISABLE_PORTMAPPER")`, "registry.go DisablePortMapping sets TS_DISABLE_PORTMAPPER"},
	} {
		b, err := os.ReadFile(filepath.Join(src, p.file))
		if err != nil {
			t.Fatalf("tailscale.com source: %v (moved? %s)", err, p.netd)
		}
		if !strings.Contains(string(b), p.want) {
			t.Errorf("tailscale.com %s no longer contains %q, which netd depends on (%s): find its new form and update both", p.file, p.want, p.netd)
		}
	}
}

// tailscaleSource is the source directory of the tailscale.com this build
// uses (go.mod's pin, in the module cache).
func tailscaleSource(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH to locate the tailscale.com module")
	}
	out, err := exec.Command(goBin, "list", "-m", "-f", "{{.Dir}}", "tailscale.com").Output()
	if err != nil {
		t.Fatalf("go list -m tailscale.com: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		t.Fatal("go list -m tailscale.com: no Dir")
	}
	return dir
}
