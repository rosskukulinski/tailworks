package netd_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// TestKillLinger (#1101): a kill with Linger resets the node's flows and
// returns without waiting out the linger, and the node stays up, serving
// nothing: a new connection is refused at once instead of black-holed, as
// a reset flow's next segment draws a RST. EndLinger closes it at once. A
// node with no flows to reset closes at once, as before.
func TestKillLinger(t *testing.T) {
	ctl := startControl(t)
	rundir := newRundir(t)
	reg, err := netd.New(netd.Config{ControlURL: ctl.URL, StateRoot: filepath.Join(rundir, "state"), Keys: (&countingMint{}).source(),
		Upstream: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ip := map[string]string{}
	for _, id := range []string{"busy", "idle"} {
		o, err := reg.Create(id, netd.ObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := o.Ready(ctx); err != nil {
			t.Fatal(err)
		}
		ip[id] = o.IPv4().String()
	}
	client, err := nettest.NewNode(ctx, ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(rundir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err := client.WaitPeers(ctx, ip["busy"], ip["idle"]); err != nil {
		t.Fatal(err)
	}
	// dial reports whether a new connection to id is refused (the node is
	// up) or times out (it is closed: testcontrol keeps it in netmaps).
	// Neither wait is a bound under test. A refusal takes milliseconds, so
	// upWait only detects a failure. Nothing answers for a closed node, so
	// closedWait is only how long to listen.
	const upWait, closedWait = 20 * time.Second, 2 * time.Second
	dial := func(id string, wait time.Duration) string {
		dctx, dcancel := context.WithTimeout(ctx, wait)
		defer dcancel()
		c, err := client.Dial(dctx, "tcp", ip[id]+":80")
		switch {
		case err == nil:
			c.Close()
			return "accepted"
		case strings.Contains(err.Error(), "refused"):
			return "refused"
		case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout"):
			return "timed out"
		}
		return err.Error()
	}

	// An open flow on busy: a kept-alive connection, after one request.
	c, err := client.Dial(ctx, "tcp", ip["busy"]+":80")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: busy\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	opts := netd.KillOptions{Reason: "fenced", KeepState: true, SkipDelete: true, Linger: time.Minute}
	st := time.Now()
	rep, err := reg.Kill(ctx, "busy", opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.FlowsAborted != 1 {
		t.Fatalf("flows aborted: %d, want 1", rep.FlowsAborted)
	}
	if d := time.Since(st); d > 30*time.Second { // a loose bound: the linger is a minute
		t.Fatalf("Kill took %v: it waited out the linger", d)
	}
	c.SetReadDeadline(time.Now().Add(30 * time.Second)) // detects a failure only
	if _, err := br.ReadByte(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the open connection was not reset: %v", err)
	}
	if got := dial("busy", upWait); got != "refused" {
		t.Fatalf("lingering node: a new connection %s, want refused", got)
	}
	reg.EndLinger("busy")
	if got := dial("busy", closedWait); got != "timed out" {
		t.Fatalf("after EndLinger: a new connection %s, want timed out (node closed)", got)
	}

	rep, err = reg.Kill(ctx, "idle", opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.FlowsAborted != 0 {
		t.Fatalf("idle: flows aborted %d", rep.FlowsAborted)
	}
	if got := dial("idle", closedWait); got != "timed out" {
		t.Fatalf("a node with no flows lingered: a new connection %s, want timed out (node closed)", got)
	}
}
