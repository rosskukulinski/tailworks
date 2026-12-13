//go:build linux

package procsb_test

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/procsb"
)

// seccompFilters reads a /proc/<pid>/status text the way procsb does.
func seccompFilters(status string) int {
	n, mode := 0, 0
	for _, l := range strings.Split(status, "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "Seccomp":
			mode, _ = strconv.Atoi(v)
		case "Seccomp_filters":
			n, _ = strconv.Atoi(v)
		}
	}
	if n == 0 && mode == 2 {
		n = 1
	}
	return n
}

// TestConfined: Confined judges a process on its own marks (no_new_privs
// and a seccomp filter), without this process as the baseline. This
// unsandboxed test process is not confined; an unknown pid is (fail
// closed); a child launched through the procsb launcher is, and
// Sandboxed agrees from an unsandboxed parent.
func TestConfined(t *testing.T) {
	st, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(st), "NoNewPrivs:\t1") && seccompFilters(string(st)) >= 1 {
		t.Skip("the test process itself carries a sandbox's marks")
	}
	if procsb.Confined(os.Getpid()) {
		t.Fatalf("this unsandboxed process counts as confined:\n%s", st)
	}
	if !procsb.Confined(math.MaxInt32) { // above pid_max on every kernel
		t.Fatal("an unknown pid is not confined; it must fail closed")
	}

	needLandlock(t)
	dir := t.TempDir()
	p := writeProfile(t, dir, procsb.Profile{Exec: []string{"/bin/sleep"}, Own: []string{filepath.Join(dir, "own")}})
	cmd := procsb.Command(self(t), p, "/bin/sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	pid := cmd.Process.Pid
	deadline := time.Now().Add(10 * time.Second)
	for !procsb.Confined(pid) { // the launcher applies the profile, then execs sleep
		if time.Now().After(deadline) {
			st, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
			t.Fatalf("a child under the launcher never counted as confined:\n%s", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !procsb.Sandboxed(pid) {
		t.Error("Confined and Sandboxed disagree about a launched child seen from its unsandboxed parent")
	}
}
