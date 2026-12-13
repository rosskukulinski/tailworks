package hostd

import (
	"fmt"

	"github.com/rosskukulinski/tailworks/netd"
)

// The runtime's text in hostd's errors (#1107 follow-up).
//
// A refusal from the platform (a cron run, a queue batch) and net/http's
// error for a call to it quote what the runtime sent. That comes from the
// sandboxed side: tenant code in a Node app, a compromised workerd, a
// microVM's guest. These errors reach hostd's log and, for the store
// admin, the API caller, so the runtime's text goes in redacted, with its
// control characters replaced and clipped (printable, as for the kill's
// and the approval delivery's errors).

// runtimeTextMax bounds the runtime's text quoted in one error.
const runtimeTextMax = 512

// runtimeText is s from the runtime, made safe to quote in an error.
func runtimeText(s string) string { return printable(netd.Redact(s), runtimeTextMax) }

// runtimeRefusal is the error for the platform's non-200 answer to a run
// of what (for example "cron run", "queue batch").
func runtimeRefusal(what string, status int, body []byte) error {
	return fmt.Errorf("platform refused the %s: %d %s", what, status, runtimeText(string(body)))
}
