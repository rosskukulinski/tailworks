package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/queuecfg"
)

// fakeQueueMgmt is mgmt's queue claim and extend, in memory, on the
// caller's clock (synctest's virtual one): a pull claims the visible
// messages for vis (attempts +1, a new lease), an extend pushes a current
// lease's expiry to now+vis. pullDelay[i] holds the i-th pull before mgmt
// sees it, as a slow request on a loaded host would.
type fakeQueueMgmt struct {
	mu        sync.Mutex
	msgs      []*fakeQueueMsg
	pulls     int
	pullDelay map[int]time.Duration
	leaseSeq  int
}

type fakeQueueMsg struct {
	id        string
	lease     string
	attempts  int64
	visibleAt time.Time
}

func (f *fakeQueueMgmt) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	var out any
	switch {
	case strings.HasSuffix(req.URL.Path, "/messages/pull"):
		var o mgmtapi.QueuePullOpts
		if err := json.Unmarshal(body, &o); err != nil {
			return nil, err
		}
		f.mu.Lock()
		d := f.pullDelay[f.pulls]
		f.pulls++
		f.mu.Unlock()
		time.Sleep(d)
		f.mu.Lock()
		res := mgmtapi.QueuePullResult{Messages: []mgmtapi.QueueMessage{}}
		now := time.Now()
		for _, m := range f.msgs {
			if len(res.Messages) == o.BatchSize || now.Before(m.visibleAt) {
				continue
			}
			f.leaseSeq++
			m.lease = fmt.Sprintf("l%d", f.leaseSeq)
			m.attempts++
			m.visibleAt = now.Add(time.Duration(o.VisibilityTimeoutMs) * time.Millisecond)
			res.Messages = append(res.Messages, mgmtapi.QueueMessage{ID: m.id, LeaseID: m.lease, Attempts: m.attempts})
		}
		f.mu.Unlock()
		out = res // nothing visible: answer at once rather than long-poll
	case strings.HasSuffix(req.URL.Path, "/messages/ack"):
		var a mgmtapi.QueueAck
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, err
		}
		f.mu.Lock()
		var res mgmtapi.QueueAckResult
		for _, l := range a.Extend {
			for _, m := range f.msgs {
				if m.lease == l {
					m.visibleAt = time.Now().Add(time.Duration(a.VisibilityTimeoutMs) * time.Millisecond)
					res.Extended++
				}
			}
		}
		f.mu.Unlock()
		out = res
	default:
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	b, _ := json.Marshal(out)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b)), Request: req}, nil
}

func (f *fakeQueueMgmt) attempts(id string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.msgs {
		if m.id == id {
			return m.attempts
		}
	}
	return -1
}

// TestClaimBatchFillKeepsLeases (#1141): a batch's fill phase that outlasts
// the visibility timeout (here one fill pull reaches mgmt 2×vis after the
// first claim) must not claim the batch's first message a second time.
// Before the fix nothing extended the leases until runBatch, so the fill
// pull re-claimed m1: the batch held it twice and its attempts went to 2.
// It runs on synctest's virtual clock, so the slow pull is exact.
func TestClaimBatchFillKeepsLeases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const vis = 3 * time.Second
		f := &fakeQueueMgmt{
			msgs:      []*fakeQueueMsg{{id: "m1"}},
			pullDelay: map[int]time.Duration{1: 2 * vis}, // the first fill pull
		}
		h := &Host{
			mgmt: &mgmtapi.Client{Base: "http://mgmt", HTTP: &http.Client{Transport: f}},
			log:  slog.New(slog.DiscardHandler),
		}
		w := &workload{name: "app", tenantID: "t1", epoch: 1}
		k := queueRunKey{"t1", "app", "d1", "q", 0}
		one := 1
		c := queuecfg.Consumer{Queue: "q", MaxBatchSize: 2, MaxBatchTimeout: &one}

		batch, keep, err := h.claimBatch(context.Background(), w, k, c, vis)
		if err != nil {
			t.Fatal(err)
		}
		defer keep.Stop()
		var ids []string
		for _, m := range batch {
			ids = append(ids, fmt.Sprintf("%s(attempt %d)", m.ID, m.Attempts))
		}
		if len(batch) != 1 || batch[0].ID != "m1" || batch[0].Attempts != 1 {
			t.Fatalf("batch = %v, want just m1(attempt 1)", ids)
		}
		if got := f.attempts("m1"); got != 1 {
			t.Fatalf("mgmt counts %d attempts of m1, want 1", got)
		}

		// The extensions go on after the fill, until runBatch stops them:
		// m1 stays hidden however long queue() runs.
		time.Sleep(10 * vis)
		if more, _, err := h.claimBatch(context.Background(), w, k, queuecfg.Consumer{Queue: "q", MaxBatchSize: 1}, vis); err != nil || len(more) != 0 {
			t.Fatalf("claim while the batch is held = %v, %v; want nothing", more, err)
		}
		keep.Stop()
		synctest.Wait()
		time.Sleep(vis + time.Second)
		more, keep2, err := h.claimBatch(context.Background(), w, k, queuecfg.Consumer{Queue: "q", MaxBatchSize: 1}, vis)
		keep2.Stop()
		if err != nil || len(more) != 1 || more[0].Attempts != 2 {
			t.Fatalf("claim after Stop and vis = %v, %v; want m1 again (attempt 2)", more, err)
		}
	})
}
