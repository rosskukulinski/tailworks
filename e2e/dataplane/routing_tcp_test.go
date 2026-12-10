//go:build e2edataplane

package dataplane

// The routing loop's outbound TCP workload (#778): rt-tcp, a Durable Object
// (testdata/routing/tcp) that holds long-lived connect() tunnels to a peer
// the harness runs on rt-rec. The peer talks first on each tunnel, as the
// WebSocket clients do: it sends a numbered line every 200 ms and the
// object answers each with its (host, epoch). Those answers feed N1 (no
// copy past its fence answers) and N5 (a message left unanswered has its
// tunnel closed in time), so an open tunnel that keeps relaying across a
// stall (#769) is caught.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// rtTCPPort is the port the peer listens on, on rt-rec.
const rtTCPPort = 7000

// rtTCPTunnel is one tunnel the object opened, as the peer accepted it,
// after its hello line.
type rtTCPTunnel struct {
	conn  net.Conn
	r     *bufio.Reader
	hello rtTCPLine
}

// rtTCPLine is a line the object sends on a tunnel: the hello (S and P 0),
// an answer to S, or its own push P, written at T (unix ms).
type rtTCPLine struct {
	C     string `json:"c"`
	S     int    `json:"s"`
	P     int    `json:"p"`
	T     int64  `json:"t"`
	Host  string `json:"host"`
	Epoch int64  `json:"epoch"`
	Boot  string `json:"boot"`
}

// rtTCPPeer is the harness's end of the object's tunnels: it hands each
// accepted tunnel to the client waiting for its connection ID.
type rtTCPPeer struct {
	mu   sync.Mutex
	wait map[string]chan rtTCPTunnel
}

// serveTCPPeer listens on n:rtTCPPort and returns the peer, and the
// address the object dials (env.PEER).
func serveTCPPeer(n *nettest.Node) (*rtTCPPeer, string, error) {
	ln, err := n.Listen("tcp", fmt.Sprintf(":%d", rtTCPPort))
	if err != nil {
		return nil, "", err
	}
	p := &rtTCPPeer{wait: map[string]chan rtTCPTunnel{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.accept(c)
		}
	}()
	return p, fmt.Sprintf("%s:%d", n.IP4, rtTCPPort), nil
}

func (p *rtTCPPeer) accept(c net.Conn) {
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	l, err := r.ReadBytes('\n')
	var hello rtTCPLine
	if err != nil || json.Unmarshal(l, &hello) != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	p.mu.Lock()
	ch := p.wait[hello.C]
	delete(p.wait, hello.C)
	p.mu.Unlock()
	if ch == nil {
		c.Close() // nobody waits for it (gave up)
		return
	}
	ch <- rtTCPTunnel{conn: c, r: r, hello: hello}
}

// expect registers a client waiting for the tunnel of connection conn.
func (p *rtTCPPeer) expect(conn string) chan rtTCPTunnel {
	ch := make(chan rtTCPTunnel, 1)
	p.mu.Lock()
	p.wait[conn] = ch
	p.mu.Unlock()
	return ch
}

// forget gives up on conn's tunnel, closing it if it came meanwhile.
func (p *rtTCPPeer) forget(conn string, ch chan rtTCPTunnel) {
	p.mu.Lock()
	delete(p.wait, conn)
	p.mu.Unlock()
	select {
	case t := <-ch:
		t.conn.Close()
	default:
	}
}

// probeTCP asks the object for its ident (no tunnel).
func (w *rworkload) probeTCP(dns, via, kind string) rtOp {
	op := rtOp{Path: "tcp-get", Via: via}
	if kind == "probe" {
		op.Path = "probe-tcp"
	}
	w.do(w.cli, "http://"+dns+"/tcp/r1", &op, kind == "probe")
	return op
}

// runTCP starts three tunnel clients.
func (w *rworkload) runTCP() {
	for i := range 3 {
		w.wg.Add(1)
		go w.tcpClient(fmt.Sprintf("t%d", i))
	}
}

// tcpClient keeps one tunnel open (asking the object for a new one after it
// closes) and sends a sequence number on it every 200 ms; each tunnel gets
// a new connection ID. Its events go to the history as "tcp", in wsEv's
// shape (open, dial-fail, send, send-fail, recv, close, stop).
func (w *rworkload) tcpClient(k string) {
	defer w.wg.Done()
	for gen := 1; ; gen++ {
		select {
		case <-w.stop:
			return
		default:
		}
		conn := fmt.Sprintf("%s.%d", k, gen)
		d := w.c.tgs["rt-tcp"].get()
		ch := w.tcp.expect(conn)
		// The request that keeps the object's tunnel open: it streams for as
		// long as the tunnel lasts.
		ctx, cancel := context.WithCancel(context.Background())
		reqDone := make(chan string, 1)
		go func() {
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+d.Endpoint.MagicDNS+"/tcp/r1?c="+conn, nil)
			resp, err := w.wsHC.Do(req)
			if err != nil {
				reqDone <- err.Error()
				return
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			reqDone <- fmt.Sprintf("%d %s", resp.StatusCode, strings.TrimSpace(string(b[:min(len(b), 200)])))
		}()
		var tun rtTCPTunnel
		fail := ""
		select {
		case tun = <-ch:
		case e := <-reqDone:
			fail = "request ended: " + e
		case <-time.After(10 * time.Second):
			fail = "no tunnel within 10s"
		case <-w.stop:
			cancel()
			w.tcp.forget(conn, ch)
			return
		}
		if fail != "" {
			cancel()
			w.tcp.forget(conn, ch)
			w.h.add("tcp", wsEv{Conn: conn, Kind: "dial-fail", At: time.Now(), Via: d.Host, Err: fail})
			select {
			case <-w.stop:
				return
			case <-time.After(time.Second):
			}
			continue
		}
		via := tun.hello.Host
		if via == "" {
			via = d.Host
		}
		w.h.add("tcp", wsEv{Conn: conn, Kind: "open", At: time.Now(), Via: via, Host: tun.hello.Host, Epoch: tun.hello.Epoch, Boot: tun.hello.Boot})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				l, err := tun.r.ReadBytes('\n')
				if err != nil {
					w.h.add("tcp", wsEv{Conn: conn, Kind: "close", At: time.Now(), Via: via, Err: err.Error()})
					return
				}
				var m rtTCPLine
				json.Unmarshal(l, &m)
				if m.P > 0 {
					w.h.add("tcp", wsEv{Conn: conn, Kind: "push", S: m.P, At: time.Now(), Via: via, Host: m.Host, Epoch: m.Epoch, Boot: m.Boot, Gen: m.T})
					continue
				}
				w.h.add("tcp", wsEv{Conn: conn, Kind: "recv", S: m.S, At: time.Now(), Via: via, Host: m.Host, Epoch: m.Epoch, Boot: m.Boot})
			}
		}()
		s := 0
		t := time.NewTicker(200 * time.Millisecond)
	send:
		for {
			select {
			case <-w.stop:
				break send
			case <-done:
				break send
			case <-t.C:
				s++
				tun.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if _, err := fmt.Fprintf(tun.conn, "{\"s\":%d}\n", s); err != nil {
					// Not sent: the tunnel is going away; the reader
					// records the close.
					w.h.add("tcp", wsEv{Conn: conn, Kind: "send-fail", S: s, At: time.Now(), Via: via, Err: err.Error()})
					tun.conn.Close()
					<-done
					break send
				}
				w.h.add("tcp", wsEv{Conn: conn, Kind: "send", S: s, At: time.Now(), Via: via})
			}
		}
		t.Stop()
		select {
		case <-w.stop:
			// Give the last answers a moment, then stop (not a close by the
			// object).
			time.Sleep(2 * time.Second)
			w.h.add("tcp", wsEv{Conn: conn, Kind: "stop", At: time.Now(), Via: via})
			tun.conn.Close()
			<-done
			cancel()
			return
		default:
		}
		tun.conn.Close()
		cancel()
		time.Sleep(500 * time.Millisecond)
	}
}

// tcpAnswers are what the object wrote on its tunnels, as N1 judges them:
// an answer as sent when the peer sent the line it answers, and a push as
// sent when the object wrote it. A push the old copy wrote after a newer
// copy answered (while hostd was stopped) must never reach the peer.
func tcpAnswers(h *rhist) []answer {
	var out []answer
	sent := map[string]time.Time{}
	for _, e := range h.tcp {
		switch e.Kind {
		case "push":
			if e.Epoch > 0 && e.Gen > 0 {
				out = append(out, answer{"tcp-push", e.Via, time.UnixMilli(e.Gen), e.At, ident{Host: e.Host, Epoch: e.Epoch}})
			}
		case "send":
			sent[fmt.Sprintf("%s/%d", e.Conn, e.S)] = e.At
		case "recv":
			if e.Epoch > 0 {
				s, ok := sent[fmt.Sprintf("%s/%d", e.Conn, e.S)]
				if !ok {
					s = e.At
				}
				out = append(out, answer{"tcp", e.Via, s, e.At, ident{Host: e.Host, Epoch: e.Epoch}})
			}
		}
	}
	return out
}
