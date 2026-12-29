package hostd_test

import (
	"context"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestFenceClosesOpenWebSockets (#572, data-plane routing loop): when a
// stateful workload's lease is revoked (here: it moves to another host),
// its old copy stops answering at once, on WebSockets that are already
// open too. hostd used to stop workerd first (SIGTERM, then up to 3 s for
// it to drain) and reset the node's flows only after that, so the fenced
// copy kept answering open sockets for up to 3 s after the revoke.
func TestFenceClosesOpenWebSockets(t *testing.T) {
	t.Parallel()
	s, _, ws := openWSFence(t)
	e := s.e
	defer ws.CloseNow()

	// Each reply is the echo of a numbered message, so it is judged by when
	// that message was sent, not by when this reader got to it: on a loaded
	// runner the reader can be descheduled for a while and pick up replies
	// the fenced copy sent before the revoke (#799).
	var (
		mu      sync.Mutex
		sent    = map[string]time.Time{}
		replies []time.Time // when each echoed message was sent
	)
	closed := make(chan time.Time, 1)
	go func() {
		for {
			_, msg, err := ws.Read(context.Background())
			if err != nil {
				closed <- time.Now()
				return
			}
			mu.Lock()
			replies = append(replies, sent[string(msg)])
			mu.Unlock()
		}
	}()
	// The socket answers before the move.
	mu.Lock()
	sent["hello"] = time.Now()
	mu.Unlock()
	if err := ws.Write(context.Background(), websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(replies)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no echo before the move")
		}
	}

	// Keep talking on the open socket while the lease moves to h2: h1's
	// next heartbeat carries the revoke and it undeploys the workload.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			msg := fmt.Sprint(i)
			mu.Lock()
			sent[msg] = time.Now() // before the write, so never later than the send
			mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := ws.Write(ctx, websocket.MessageText, []byte(msg))
			cancel()
			if err != nil {
				return
			}
		}
	}()
	e.StartHost("h2")
	if _, err := e.FM.MoveWorkload(e.TenantID, "wsfence", "h2"); err != nil {
		t.Fatal(err)
	}
	// revoked: when h1 starts stopping the workload (its status turns
	// "stopped" before anything else in undeploy). Once the undeploy is
	// done, h1's next assignment sync no longer lists the workload and its
	// status leaves it out (#835): if a loaded runner's poll missed the
	// stopped window, time from when it left the status, a later (looser)
	// bound.
	var revoked time.Time
	for deadline := time.Now().Add(30 * time.Second); revoked.IsZero(); time.Sleep(2 * time.Millisecond) {
		listed := false
		for _, w := range e.Host.Status().Workloads {
			if w.Workload != "wsfence" {
				continue
			}
			listed = true
			if w.Status == "stopped" {
				revoked = time.Now()
			}
		}
		if !listed {
			revoked = time.Now()
			t.Log("the poll missed the stopped status; timing from when the workload left h1's status")
		}
		if revoked.IsZero() && time.Now().After(deadline) {
			t.Fatal("h1 never stopped the workload after the move")
		}
	}
	// 10 s is not a bound under test, only how long to wait for a close
	// that should take milliseconds (the bounds below). The socket stays
	// open only if no RST from the fenced node reaches this client while
	// the node is up (#1101, TestFenceResetsCallerAfterLostRST).
	var closedAt time.Time
	select {
	case closedAt = <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the open WebSocket to the fenced copy was not closed within 10 s of the revoke")
	}
	mu.Lock()
	defer mu.Unlock()
	// The bounds are the behaviour under test: the fence aborts the node's
	// flows within milliseconds of the revoke (#653 measured 0.56 ms; #799
	// at most 18 ms under load), while the bug it guards against kept
	// answering for 200 ms per node (#653) or the whole 3 s workerd drain
	// (#572). slack covers messages already in flight and the status poll.
	// closeBound is looser because closedAt is when this test's reader saw
	// the reset, which a loaded runner can delay.
	const (
		slack      = 300 * time.Millisecond
		closeBound = 2 * time.Second
	)
	late := 0
	for _, r := range replies {
		if r.After(revoked.Add(slack)) {
			late++
		}
	}
	t.Logf("closed %v after the revoke; %d replies in all, %d to messages sent more than %v after it", closedAt.Sub(revoked), len(replies), late, slack)
	if late > 0 {
		t.Errorf("the fenced copy answered %d messages sent on an open WebSocket more than %v after its lease was revoked", late, slack)
	}
	if closedAt.Sub(revoked) > closeBound {
		t.Errorf("the open WebSocket was closed %v after the revoke, want ≤ %v", closedAt.Sub(revoked), closeBound)
	}
}

// TestFenceResetsCallerAfterLostRST (#1101): the fence resets a caller's
// open connection with one RST, sent at the abort. netd used to close the
// fenced node KillFlushDelay (50 ms) later. A RST that had not left by
// then (a loaded runner: load ~32 when #1101 failed) was dropped with the
// node, as was one lost on the way, and nothing else could reach the
// caller: its socket stayed open until its own TCP timeout, minutes
// later. The abort itself saw the flow every time. The node now lingers
// (fenceLinger) and netstack answers the caller's next segment with
// another RST. Here the client loses every RST from the fenced node for
// lose. Before the fix the socket was never closed (as with 70 ms; with
// 30 ms, under the 50 ms, it was).
func TestFenceResetsCallerAfterLostRST(t *testing.T) {
	t.Parallel()
	s, ip, ws := openWSFence(t)
	defer ws.CloseNow()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := ws.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	// The caller keeps talking, as in TestFenceClosesOpenWebSockets: the
	// fenced node answers these segments (and their retransmissions).
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := ws.Write(ctx, websocket.MessageText, []byte("hi"))
			cancel()
			if err != nil {
				return
			}
		}
	}()
	const lose = 500 * time.Millisecond
	dropped := s.client.LoseRSTs(netip.MustParseAddr(ip), lose)
	s.e.StartHost("h2")
	if _, err := s.e.FM.MoveWorkload(s.e.TenantID, "wsfence", "h2"); err != nil {
		t.Fatal(err)
	}
	// Not a bound under test: with the fix the reset comes about lose
	// after the revoke; without it, never.
	moved := time.Now()
	select {
	case <-closed:
	case <-time.After(30 * time.Second):
		t.Fatalf("the open WebSocket to the fenced copy was not reset within 30 s of the move (%d RSTs from it lost)", dropped())
	}
	t.Logf("reset %v after the move; %d RSTs from the fenced node lost", time.Since(moved).Round(time.Millisecond), dropped())
	if dropped() == 0 {
		t.Fatal("no RST from the fenced node was lost: this did not test a lost RST")
	}
}

// openWSFence deploys the wsfence fixture on h1 and opens a WebSocket to its
// Room object through the workload's node, at ip.
func openWSFence(t *testing.T) (s *suite, ip string, ws *websocket.Conn) {
	t.Helper()
	s = startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}}, nil)
	dep := s.e.Deploy(hostdtest.Fixture("wsfence"), "wsfence", nil)
	wl := s.e.WaitActive("wsfence", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	wctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Else the WebSocket's first retransmission can come after fenceLinger.
	if err := s.client.WarmPath(wctx, wl.IP+":80"); err != nil {
		t.Fatalf("warm the path to %s: %v", wl.IP, err)
	}
	for i := 0; ; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c, _, err := websocket.Dial(ctx, "ws://"+wl.IP+"/ws", &websocket.DialOptions{HTTPClient: s.client.HTTPClient(0)})
		cancel()
		if err == nil {
			return s, wl.IP, c
		}
		if i > 50 {
			t.Fatalf("dial: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
