//go:build linux || darwin

package vm

// Fuzz harnesses for the host end of a guest's vsock connections
// (THREAT-MODEL.md B1: after a V8 escape or a container breakout the guest
// is hostile; issue #937). route decides from a connection's first line
// what it is, readCtl consumes the authenticated control channel, and
// fcExec.demux the frames of one exec's stdio stream. Oracles: no bytes
// make them panic or hang; a connection acts on hostd (becomes the control
// channel, records an event, reaches an exec) only with the token that
// names it; what the host records is exactly what the authenticated guest
// said, in order and within the agent's bounds; an exec stream's bytes
// reach the right pipe intact and an unknown frame kind is skipped without
// losing the frame boundary.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/internal/version"
)

// The one exec waiting for its stdio stream in FuzzRoute. Its token is
// short so the fuzzer can find it; real ones are 256-bit (newToken).
const (
	fuzzExec  = "e1"
	fuzzToken = "tok"
)

// maxFirstLine is route's reader size: a first line longer than this
// (newline included) is refused before it is parsed.
const maxFirstLine = 64 << 10

// FuzzRoute feeds route one connection whose bytes the fuzzer chose; with
// auth, an authentic hello line (this boot's token) goes first, so the
// bytes are the guest's control messages. Without the token nothing the
// connection says is recorded, and it never becomes the control channel;
// an exec stream reaches its exec only when the first line names the exec
// and carries its token, and then the exec gets every byte after that line
// and no other. With the token, the events the agent holds are exactly the
// decodable non-resp, non-log lines, in order, at most 256; boot, pooled
// and ready are seen; a resp answers its pending op once.
func FuzzRoute(f *testing.F) {
	f.Add(false, []byte(`{"type":"hello"}`+"\n"+`{"type":"ready"}`+"\n"))
	f.Add(false, []byte(`{"type":"hello","token":"`+strings.Repeat("0", 64)+`"}`+"\n"))
	f.Add(false, []byte(`{"type":"stream","exec":"e1","token":"tok"}`+"\n"+"frames follow"))
	f.Add(false, []byte(`{"type":"stream","exec":"e1","token":"to"}`+"\n"))
	f.Add(false, []byte(`{"type":"stream","exec":"e2","token":"tok"}`+"\n"))
	f.Add(false, []byte(`{"type":"stream","exec":"e1","token":"tok"}`)) // no newline: not a line
	f.Add(false, []byte(`{"type":"ready","token":"tok"}`+"\n"))
	f.Add(false, []byte(`{"type":"resp","id":1}`+"\n"))
	f.Add(false, []byte("not json\n"))
	f.Add(false, []byte(`{"type":"hello"}`))
	f.Add(false, append(append([]byte(`{"type":"hello","token":"`), bytes.Repeat([]byte("a"), maxFirstLine)...), []byte("\"}\n")...))
	f.Add(true, []byte(`{"type":"boot","stages":{"init":1}}`+"\n"+`{"type":"ready","uptimeMs":5}`+"\n"+`{"type":"log","text":"x"}`+"\n"+`{"type":"resp","id":1,"text":"ok"}`+"\n"))
	f.Add(true, []byte(`{"type":"workerd-exit","exitCode":1,"error":"boom"}`+"\n"+`{"type":"pooled","stages":{"warm":2}}`+"\n"))
	f.Add(true, []byte(`{"type":"resp","id":1}`+"\n"+`{"type":"resp","id":1}`+"\n"+`{"type":"resp","id":2}`+"\n"))
	f.Add(true, []byte("garbage\n{\"type\":\"ready\"}\r\nnull\n[1]\n"))
	f.Add(true, bytes.Repeat([]byte(`{"type":"boot"}`+"\n"), 300)) // past the 256-event bound
	f.Add(true, []byte(`{"type":"ready","stages":{"`+strings.Repeat("k", 100)+`":1}}`+"\n"))
	f.Fuzz(func(t *testing.T, auth bool, data []byte) {
		a := testAgent()
		s := newCtrState()
		streamCh := make(chan net.Conn, 1)
		s.streams[fuzzExec] = &pendingStream{token: fuzzToken, ch: streamCh}
		a.onStream = s.attach
		var onEvents atomic.Int32
		a.onEvent = func(proto.Msg) bool { onEvents.Add(1); return false }
		resp := make(chan proto.Msg, 1)
		a.pending[1] = resp

		wire := data
		if auth {
			hello, err := json.Marshal(proto.Msg{Type: "hello", Token: a.ctlToken, Proto: version.GuestProtocol})
			if err != nil {
				t.Fatal(err)
			}
			wire = append(append(hello, '\n'), data...)
		}
		host, guest := net.Pipe()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			guest.Write(wire)
			guest.Close()
		}()
		routed := make(chan struct{})
		go func() {
			defer close(routed)
			a.route(host)
		}()
		select {
		case <-routed:
		case <-time.After(10 * time.Second):
			t.Fatal("route did not return")
		}
		// A stream handed to the exec: read it to the end (the guest end is
		// still writing it).
		var stream net.Conn
		var payload []byte
		select {
		case stream = <-streamCh:
			payload, _ = io.ReadAll(stream)
			stream.Close()
		default:
		}
		host.Close()
		wg.Wait()

		// What the first line is.
		nl := bytes.IndexByte(wire, '\n')
		lineOK := nl >= 0 && nl+1 <= maxFirstLine
		var first proto.Msg
		firstOK := lineOK && json.Unmarshal(wire[:nl+1], &first) == nil
		wantStream := firstOK && first.Type == proto.ExecStreamHello
		wantHandover := wantStream && first.Exec == fuzzExec && first.Token == fuzzToken
		wantCtl := auth && lineOK

		a.mu.Lock()
		ctl, conns, nEvents, nPending := a.ctl, a.ctlConns, len(a.events), len(a.pending)
		a.mu.Unlock()
		if (ctl != nil) != wantCtl || (conns == 1) != wantCtl {
			t.Fatalf("control channel set %v (connections %d), want %v for auth=%v first line %q", ctl != nil, conns, wantCtl, auth, wire[:min(len(wire), 80)])
		}
		if (stream != nil) != wantHandover {
			t.Fatalf("stream handed to the exec: %v, want %v for first line %q", stream != nil, wantHandover, wire[:min(len(wire), 80)])
		}
		s.mu.Lock()
		_, waiting := s.streams[fuzzExec]
		s.mu.Unlock()
		if wantHandover {
			if !bytes.Equal(payload, wire[nl+1:]) {
				t.Fatalf("the exec got %q, want the bytes after the first line %q", payload, wire[nl+1:])
			}
			if waiting {
				t.Fatal("the stream token was not consumed by its use")
			}
		} else if !waiting {
			t.Fatal("a refused connection took the pending exec's stream")
		}
		if !wantCtl {
			if nEvents != 0 || onEvents.Load() != 0 || a.readyOK.Load() || a.pooledOK.Load() || a.boots != 0 || len(a.Info().GuestStages) != 0 || len(resp) != 0 || nPending != 1 {
				t.Fatalf("an unauthenticated connection acted on the agent: events %d, onEvent %d, ready %v, pooled %v, boots %d, stages %v, resp %d, pending %d",
					nEvents, onEvents.Load(), a.readyOK.Load(), a.pooledOK.Load(), a.boots, a.Info().GuestStages, len(resp), nPending)
			}
			return
		}

		// Authenticated: the agent recorded exactly what the guest said.
		// The same scanner and decoder readCtl uses (a CR before the
		// newline is dropped, a last line without one still counts).
		sc := bufio.NewScanner(bytes.NewReader(wire))
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		var wantEvents []string
		var wantOnEvent, wantBoots int
		var wantReady, wantPooled, wantResp bool
		wantStages := map[string]float64{}
		for sc.Scan() {
			var m proto.Msg
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			if m.Type == "resp" {
				if m.ID == 1 {
					wantResp = true
				}
				continue
			}
			if len(wantEvents) < 256 && m.Type != "log" {
				wantEvents = append(wantEvents, m.Type)
			}
			wantOnEvent++
			switch m.Type {
			case "boot":
				wantBoots++
				maps.Copy(wantStages, m.Stages)
			case "pooled":
				wantPooled = true
				maps.Copy(wantStages, m.Stages)
			case "ready":
				wantReady = true
				maps.Copy(wantStages, m.Stages)
			}
		}
		if got := a.eventTypes(); !slices.Equal(got, wantEvents) {
			t.Fatalf("events %v, want %v", got, wantEvents)
		}
		if int(onEvents.Load()) != wantOnEvent {
			t.Fatalf("onEvent called %d times, want %d", onEvents.Load(), wantOnEvent)
		}
		if a.boots != wantBoots || a.readyOK.Load() != wantReady || a.pooledOK.Load() != wantPooled {
			t.Fatalf("boots %d ready %v pooled %v, want %d %v %v", a.boots, a.readyOK.Load(), a.pooledOK.Load(), wantBoots, wantReady, wantPooled)
		}
		if (len(resp) == 1) != wantResp || nPending != map[bool]int{true: 0, false: 1}[wantResp] {
			t.Fatalf("resp delivered %v (pending left %d), want %v", len(resp) == 1, nPending, wantResp)
		}
		checkGuestStages(t, a.Info().GuestStages, wantStages)
	})
}

// checkGuestStages: every stage time Info reports is one the guest sent
// (its last value), and a guest within the bounds has all of them kept.
// checkGuestStages: the stages the agent kept are reported ones with their
// last value, within the bounds of agentbounds.go (issue #894): no key
// longer than maxGuestStageKey, and of the keys within that bound, every
// one up to maxGuestStages (a fresh agent fills up, then only updates).
func checkGuestStages(t *testing.T, got, want map[string]float64) {
	t.Helper()
	for k, v := range got {
		if w, ok := want[k]; !ok || w != v {
			t.Fatalf("guest stage %q = %v was never reported (or not last as %v)", k, v, w)
		}
		if len(k) > maxGuestStageKey {
			t.Fatalf("kept a %d-byte guest stage key, bound %d", len(k), maxGuestStageKey)
		}
	}
	valid := 0
	for k := range want {
		if len(k) <= maxGuestStageKey {
			valid++
		}
	}
	if n := min(valid, maxGuestStages); len(got) != n {
		t.Fatalf("%d guest stages kept, want %d (%d reported within the key bound, cap %d)", len(got), n, valid, maxGuestStages)
	}
}

// FuzzExecDemux: whatever a guest sends on an exec's stdio stream, demux
// never panics or hangs; every stdout and stderr byte reaches its pipe in
// order; a frame of an unknown kind is skipped by its declared length, so
// the stream stays in sync; the first exit frame ends the exec with its
// int32 code (a malformed exit payload leaves code 0: the exec's own
// guest controls its exit code either way); a malformed frame ends it with
// an error and code -1.
func FuzzExecDemux(f *testing.F) {
	exit := func(code int32) []byte {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(code))
		return frameBytes(proto.FrameExit, b[:])
	}
	f.Add(append(frameBytes(proto.FrameStdout, []byte("out")), append(frameBytes(proto.FrameStderr, []byte("err")), exit(3)...)...))
	f.Add(append(frameBytes(7, []byte("skipped")), append(frameBytes(proto.FrameStdout, []byte("after")), exit(-1)...)...))
	f.Add(append(frameBytes(proto.FrameStdin, []byte("host kind from the guest")), exit(0)...))
	f.Add(frameBytes(proto.FrameExit, []byte{1, 2, 3}))
	f.Add(append(exit(1), frameBytes(proto.FrameStdout, []byte("after exit"))...))
	f.Add([]byte{proto.FrameStdout, 0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{proto.FrameStdout, 0, 0, 0, 9, 'x'})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		host, guest := net.Pipe()
		e := &fcExec{conn: host, done: make(chan struct{})}
		e.outR, e.outW = io.Pipe()
		e.errR, e.errW = io.Pipe()
		read := func(r io.Reader) <-chan []byte {
			ch := make(chan []byte, 1)
			go func() {
				b, _ := io.ReadAll(r)
				ch <- b
			}()
			return ch
		}
		outCh, errCh := read(e.outR), read(e.errR)
		go func() {
			guest.Write(data)
			guest.Close()
		}()
		go e.demux()
		select {
		case <-e.done:
		case <-time.After(10 * time.Second):
			t.Fatal("demux did not finish")
		}
		host.Close()
		gotOut, gotErr := <-outCh, <-errCh

		var wantOut, wantErr []byte
		wantCode, wantFail := 0, false
		r := bytes.NewReader(data)
	frames:
		for {
			kind, p, err := proto.ReadFrame(r)
			if err != nil {
				wantCode, wantFail = -1, true
				break
			}
			switch kind {
			case proto.FrameStdout:
				wantOut = append(wantOut, p...)
			case proto.FrameStderr:
				wantErr = append(wantErr, p...)
			case proto.FrameExit:
				if len(p) == 4 {
					wantCode = int(int32(binary.BigEndian.Uint32(p)))
				}
				break frames
			}
		}
		if !bytes.Equal(gotOut, wantOut) || !bytes.Equal(gotErr, wantErr) {
			t.Fatalf("stdout %q stderr %q, want %q %q", gotOut, gotErr, wantOut, wantErr)
		}
		if e.code != wantCode || (e.err != nil) != wantFail {
			t.Fatalf("exit code %d err %v, want %d failed=%v", e.code, e.err, wantCode, wantFail)
		}
	})
}

func frameBytes(kind byte, p []byte) []byte {
	var b bytes.Buffer
	proto.WriteFrame(&b, kind, p)
	return b.Bytes()
}
