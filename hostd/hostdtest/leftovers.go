package hostdtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/devreap"
)

// ReapLeftovers is a test cleanup's last word on dir's processes, once the
// hosts that ran there are closed and before dir is removed (#1110). A
// workerd or node process whose command line names dir (devreap.Find) has
// outlived the hostd that started it: ReapLeftovers kills it and fails t
// naming it. Before, nothing noticed: the cleanup removed dir, the
// watchdog then had no owner file to go by, and the process ran on after
// the test binary, reparented to launchd.
func ReapLeftovers(t testing.TB, dir string) {
	t.Helper()
	ps := devreap.Find(dir)
	if len(ps) == 0 {
		return
	}
	var b strings.Builder
	pids := make([]int, 0, len(ps))
	for _, p := range ps {
		pids = append(pids, p.PID)
		fmt.Fprintf(&b, "\n\tpid %d: %s", p.PID, strings.Join(p.Args, " "))
	}
	devreap.Kill(pids)
	t.Errorf("%d process(es) still running in %s after its hosts were closed (killed now):%s", len(ps), dir, b.String())
}
