//go:build linux || darwin

package vm

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// TestSetGuestStagesBounded (issue #894): a guest's stage reports grow
// hostd's per-VM Info only within fixed bounds. A hostile guest that sends
// 10k stage keys, or a key of any length, leaves at most maxGuestStages
// keys of at most maxGuestStageKey bytes each; the stages a guest reported
// before are kept and still updated.
func TestSetGuestStagesBounded(t *testing.T) {
	long := strings.Repeat("k", maxGuestStageKey+1)
	got := mergeGuestStages(nil, map[string]float64{"init": 1, long: 2})
	if _, ok := got[long]; ok || got["init"] != 1 || len(got) != 1 {
		t.Fatalf("merge of a %d-byte key: %v", len(long), got)
	}
	many := map[string]float64{}
	for i := range 2 * maxGuestStages {
		many[fmt.Sprintf("s%04d", i)] = float64(i)
	}
	got = mergeGuestStages(got, many)
	if len(got) != maxGuestStages || got["init"] != 1 {
		t.Fatalf("after %d new keys: %d kept (init=%v), want %d", len(many), len(got), got["init"], maxGuestStages)
	}
	got = mergeGuestStages(got, map[string]float64{"init": 7})
	if got["init"] != 7 {
		t.Fatalf("a known key was not updated at the cap: init=%v", got["init"])
	}

	// Through the control channel: boot, then a flood in the ready report.
	a := testAgent()
	guestd := dialAgent(t, a, proto.Msg{Type: "hello", Token: a.ctlToken})
	waitFor(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.enc != nil })
	send := func(m proto.Msg) {
		t.Helper()
		guestd.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := guestd.enc.Encode(m); err != nil {
			t.Fatalf("send %s: %v", m.Type, err)
		}
	}
	send(proto.Msg{Type: "boot", Stages: map[string]float64{"init": 1, "mounts": 2}})
	flood := make(map[string]float64, 10000)
	for i := range 10000 {
		flood[fmt.Sprintf("stage%05d", i)] = float64(i)
	}
	flood[strings.Repeat("x", 4096)] = 1
	send(proto.Msg{Type: "ready", Stages: flood})
	waitFor(t, func() bool { return a.readyOK.Load() })
	gs := a.Info().GuestStages
	if len(gs) > maxGuestStages {
		t.Fatalf("%d guest stages kept after a flood, want ≤ %d", len(gs), maxGuestStages)
	}
	if gs["init"] != 1 || gs["mounts"] != 2 {
		t.Fatalf("the boot stages were lost: %v", gs)
	}
	for k := range gs {
		if len(k) > maxGuestStageKey {
			t.Fatalf("a %d-byte stage key was kept", len(k))
		}
	}
	send(proto.Msg{Type: "ready", Stages: map[string]float64{"init": 5}})
	waitFor(t, func() bool { return a.Info().GuestStages["init"] == 5 })
}

// TestAcceptCtlConnCap (issue #894): a guest can hold at most
// maxGuestHandshakes connections in the first-line wait at once (each
// costs hostd a 64 KiB reader for up to 30 s); the agent closes the rest
// as they arrive. A slot frees when its connection sends its line or goes
// away, so guestd's hello still gets through after a flood.
func TestAcceptCtlConnCap(t *testing.T) {
	a := testAgent()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go a.acceptCtl(ln)
	dial := func() net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}

	// A flood of connections that never send a line.
	const n = 3 * maxGuestHandshakes
	conns := make([]net.Conn, n)
	for i := range conns {
		conns[i] = dial()
	}
	// A held connection times out on read; a refused one hits EOF.
	var mu sync.Mutex
	var held, refused int
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, err := c.Read(make([]byte, 1))
			mu.Lock()
			defer mu.Unlock()
			var ne net.Error
			switch {
			case err == io.EOF:
				refused++
			case errors.As(err, &ne) && ne.Timeout():
				held++
			default:
				t.Errorf("read: %v", err)
			}
		}()
	}
	wg.Wait()
	if held != maxGuestHandshakes || refused != n-maxGuestHandshakes {
		t.Fatalf("%d of %d silent connections held open, %d refused; want %d held, %d refused",
			held, n, refused, maxGuestHandshakes, n-maxGuestHandshakes)
	}

	// The flood goes away: every slot frees, and guestd's hello becomes the
	// control channel (its own slot frees as soon as the line is read).
	for _, c := range conns {
		c.Close()
	}
	waitFor(t, func() bool { return a.handshakes.Load() == 0 })
	gc := dial()
	g := &vsockPeer{c: gc, enc: json.NewEncoder(gc), sc: bufio.NewScanner(gc)}
	if err := g.enc.Encode(proto.Msg{Type: "hello", Token: a.ctlToken}); err != nil {
		t.Fatal(err)
	}
	g.serve("guestd")
	waitFor(t, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.enc != nil })
	if got := opText(t, a); got != "guestd" {
		t.Fatalf("after the flood, op answered by %q, want guestd", got)
	}
	waitFor(t, func() bool { return a.handshakes.Load() == 0 })
}
