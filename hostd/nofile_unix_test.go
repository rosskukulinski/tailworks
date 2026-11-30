//go:build unix

package hostd

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// TestInheritNofileLimit (#614): started with a soft open-file limit of 256
// (launchd's default), hostd's children get the limit Go raised hostd to,
// not the 256 Go would otherwise restore for them.
func TestInheritNofileLimit(t *testing.T) {
	if os.Getenv("TW_NOFILE_CHILD") == "1" {
		inheritNofileLimit()
		out, err := exec.Command("sh", "-c", "ulimit -n").Output()
		if err != nil {
			t.Fatal(err)
		}
		s := strings.TrimSpace(string(out))
		if n, err := strconv.Atoi(s); s != "unlimited" && (err != nil || n <= 256) {
			t.Fatalf("child's ulimit -n = %q, want > 256", s)
		}
		return
	}
	// Re-run this test under `ulimit -S -n 256`, so Go records 256 as the
	// original soft limit.
	cmd := exec.Command("sh", "-c", `ulimit -S -n 256 && exec "$0" -test.run '^TestInheritNofileLimit$' -test.count=1`, os.Args[0])
	cmd.Env = append(os.Environ(), "TW_NOFILE_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
}
