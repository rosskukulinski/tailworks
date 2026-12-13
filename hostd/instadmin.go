package hostd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/rosskukulinski/tailworks/netd"
)

// adminAnswerMax bounds the runtime's answer to an admin request, as
// cron.go bounds its answer to a cron run (#1107). The answer comes from
// the sandboxed side: in a Node app the platform wrapper runs in the
// tenant's process, a compromised workerd can answer /_tw/admin itself,
// and a microVM's guest is the tenant's. The health probe runs for every
// instance, so without a bound any tenant could stream gigabytes into
// hostd, which serves every tenant on the host, within inst.direct's 10 s
// timeout.
const adminAnswerMax = 64 << 10

// admin sends a platform admin request (cf.tw.kind = admin, or approval)
// to the instance's runtime and returns its status and answer.
//
// err is set, and the status is 0, when there is no whole answer: the
// request failed (the runtime is down or restarting, or the connection
// broke), or the answer is over adminAnswerMax. An answer over the cap is
// a failed call, never a truncated success: hostd reads at most
// adminAnswerMax+1 bytes of it, and closing the body unread drops the
// connection. err's text can quote the runtime (net/http names a
// malformed answer in it), so a caller that passes it on redacts and
// clips it (netd.Redact, printable).
func (inst *instance) admin(tw map[string]any) (int, []byte, error) {
	blob, _ := json.Marshal(map[string]any{"tw": tw})
	req, _ := http.NewRequest("POST", "http://platform/_tw/admin", nil)
	req.Header.Set(netd.HeaderCF, string(blob))
	resp, err := inst.direct.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, adminAnswerMax+1))
	if err != nil {
		return 0, nil, fmt.Errorf("reading the runtime's admin answer: %w", err)
	}
	if len(b) > adminAnswerMax {
		return 0, nil, fmt.Errorf("the runtime's admin answer is over %d bytes (status %d)", adminAnswerMax, resp.StatusCode)
	}
	return resp.StatusCode, b, nil
}
