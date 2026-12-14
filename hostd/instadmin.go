package hostd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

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

// runtimeHeaderMax bounds the headers hostd reads of an answer on its
// clients of the runtime: inst.direct (admin requests, probes, cron runs,
// queue batches, the store admin), a Node app's included, and the
// intercept client. net/http reads up to 10 MiB of them by default, and
// quotes a malformed line in its error. runtimeDrainMax bounds what hostd
// reads of an answer it only discards (a probe's, the rest of a Node cron
// answer) before it closes it, so a runtime can't keep it reading until
// the timeout (#1107).
//
// When a body is closed before its end, here or in admin, net/http
// discards at most 256 KiB more of it, for at most 50 ms, to keep the
// connection, and otherwise drops the connection.
const (
	runtimeHeaderMax = 64 << 10
	runtimeDrainMax  = 64 << 10
)

// directClient is inst.direct for a runtime that dial reaches: workerd's
// ingress socket or a microVM's guest (workload.go).
func directClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		IdleConnTimeout:        netd.UpstreamIdleTimeout, // upstream_idle.go
		MaxResponseHeaderBytes: runtimeHeaderMax,
		DialContext:            dial,
	}}
}

// boundHeaders is tr for inst.direct, reading at most runtimeHeaderMax of
// an answer's headers. A copy: tr also carries a proxy's requests (the
// Node app's ingress), whose answers go back to the caller with headers of
// up to netd.UpstreamHeaderMax, as netd's proxy to workerd passes them.
func boundHeaders(tr *http.Transport) *http.Transport {
	tr = tr.Clone()
	tr.MaxResponseHeaderBytes = runtimeHeaderMax
	return tr
}

// admin sends a platform admin request (cf.tw.kind = admin, or approval)
// to the instance's runtime and returns its status and answer.
//
// err is set, and the status is 0, when there is no whole answer: the
// request failed (the runtime is down or restarting, or the connection
// broke), or the answer is over adminAnswerMax. An answer over the cap is
// a failed call, never a truncated success: admin reads at most
// adminAnswerMax+1 bytes of it and closes it (see runtimeDrainMax for
// what net/http reads after that). err's text can quote the runtime
// (net/http names a malformed answer in it), so a caller that passes it
// on redacts and clips it (netd.Redact, printable).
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
