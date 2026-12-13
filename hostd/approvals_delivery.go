package hostd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/rosskukulinski/tailworks/netd"
)

// deliveryCodes are the codes a decision passes on when the workload's
// runtime didn't take the approval, all of them codes of the decision
// path's own. platform.js deliverApproval answers unknown_object (the
// Workflow has no such instance: it moved, or was deleted; mgmt then tries
// the workload's other replicas) and bad_request (the engine refused the
// event); upstream_unavailable is the runtime that can't take it now.
var deliveryCodes = map[string]bool{
	"bad_request":          true,
	"unknown_object":       true,
	"upstream_unavailable": true,
}

// deliveryError is the error a decision on approval a answers when the
// workload's runtime didn't take it: inst.admin answered status (0: no
// answer) and body. The runtime is the workload's, and a microVM guest's is the
// tenant's to control, so it doesn't pick the code of hostd's answer, on
// the workload's node (POST /_tw/approvals/…) or to mgmt (POST
// /v1/approvals/decide). A code in deliveryCodes passes with the runtime's
// message (tw prints it escaped). Any other answer, including
// cap_missing, no_identity and approval_not_pending, which only hostd's
// own checks answer, is upstream_unavailable naming the runtime's status
// and code (printable, clipped), never its text (#1104, as mgmt's
// hostError does for a host's answer). The approval stays pending either
// way; the host's log has what the runtime said.
//
// err is inst.admin's (#1107): the call failed or broke off, or the
// answer was over adminAnswerMax. That is no answer, upstream_unavailable
// "did not answer", and err's text goes only to the log (redacted,
// clipped), as net/http's error can quote the runtime.
func (h *Host) deliveryError(a *Approval, status int, body []byte, err error) *apiError {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	why := ""
	if err != nil {
		status, body = 0, nil // as inst.admin returns them: nothing of a failed call counts
		why = printable(netd.Redact(err.Error()), 512)
	}
	json.Unmarshal(body, &e)
	h.log.Warn("approval not delivered", "tenant", a.TenantID, "workload", a.Workload, "workflow", a.Workflow, "instance", a.Instance,
		"status", status, "code", printable(e.Code, 64), "message", printable(netd.Redact(e.Message), 512), "err", why)
	answered := "did not answer"
	switch {
	case status == 0:
	case e.Code == "":
		answered = strings.TrimSpace(fmt.Sprintf("answered %d %s", status, http.StatusText(status)))
	default:
		answered = fmt.Sprintf("answered %d %s", status, printable(e.Code, 64))
	}
	if deliveryCodes[e.Code] {
		// The platform's own message starts "approval delivery: " too.
		if m := strings.TrimPrefix(e.Message, "approval delivery: "); m != "" {
			return &apiError{Code: e.Code, Detail: "approval delivery: " + m}
		}
		return &apiError{Code: e.Code, Detail: "approval delivery: workload " + a.Workload + " " + answered}
	}
	return &apiError{Code: "upstream_unavailable", Detail: "approval delivery: workload " + a.Workload + " " + answered}
}

// printable clips s to max runes and replaces every rune that doesn't
// print (control characters included) with '?', as mgmt's does.
func printable(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == max {
			b.WriteString("…")
			break
		}
		if !unicode.IsPrint(r) {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
