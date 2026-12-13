package hostd

// Cron triggers for the Node runtime (tailworks.jsonc node.crons, #973).
//
// A Node app has no scheduled() handler, so its triggers are Vercel-style
// path crons: on each schedule hostd sends GET <path> to the app over the
// same private transport as ingress. Scheduling, the lease rule, no-overlap,
// the timeout and draining are cron.go's, unchanged; only the delivery
// differs.
//
// The request carries a signed x-tw-caller with kind "cron" and no caller
// (getCron() in @tailworks/node verifies it; requireCaller() refuses it, so
// a cron run is never mistaken for a tailnet caller). A tailnet caller can
// GET the same path, but netd strips its x-tw-* headers, so it can't present
// a cron header.
//
// Outcome: a 2xx answer is "ok"; any other status is "exception" with the
// status and the start of the body. The run lasts until the response body
// ends, so an app that streams while it works is still in flight.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// NodeCronUserAgent is the User-Agent of a Node app's cron requests.
const NodeCronUserAgent = "tailworks-cron/1"

// invokeNodeCron runs one Node-runtime cron trigger: GET <path> on the app.
// ctx carries the run's timeout.
func (h *Host) invokeNodeCron(ctx context.Context, w *workload, inst *instance, cronExpr string, at time.Time, timeout time.Duration) (res CronResult, err error) {
	path := inst.app.Node.CronPaths[cronExpr]
	if path == "" {
		return res, &apiError{Code: "bad_request", Detail: fmt.Sprintf("deployment %s has no path for cron %q", inst.depID, cronExpr)}
	}
	key, _ := inst.node.secrets()
	if key == nil {
		return res, &apiError{Code: "upstream_unavailable", Detail: "node app is not running"}
	}
	trace := newTraceID()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://app"+path, nil)
	if err != nil {
		return res, err // validated at deploy
	}
	req.Header.Set("User-Agent", NodeCronUserAgent)
	req.Header.Set(CallerHeader, signCaller(key, map[string]any{
		"v": 1, "kind": "cron", "workload": w.name, "traceId": trace,
		"cron": map[string]any{"schedule": cronExpr, "path": path, "scheduledTime": at.UnixMilli()},
		"iat":  time.Now().UnixMilli(), "nonce": randB64(16),
	}))
	cs := h.tel.startCron(w, inst, cronExpr, trace, req) // crontrace.go
	defer func() { cs.end(res, err) }()
	timedOut := func(err error) error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// Dropping the connection is all hostd can do; the app sees its
			// request aborted.
			return fmt.Errorf("%w (%v): the request was cancelled", errCronTimeout, timeout)
		}
		return err
	}
	resp, err := (&http.Client{Transport: inst.direct.Transport}).Do(req)
	if err != nil {
		return res, timedOut(err)
	}
	defer resp.Body.Close()
	head, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, runtimeDrainMax)); err != nil { // instadmin.go (#1107)
		return res, timedOut(err)
	}
	if resp.StatusCode/100 == 2 {
		return CronResult{Outcome: "ok"}, nil
	}
	msg := fmt.Sprintf("GET %s answered %d", path, resp.StatusCode)
	if b := strings.TrimSpace(string(head)); b != "" {
		msg += ": " + b
	}
	return CronResult{Outcome: "exception", Error: netd.Redact(msg)}, nil
}
