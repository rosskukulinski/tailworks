//go:build linux

package helper

import (
	"fmt"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// Connection limits of the root helper (#891, security ledger
// H-vmhelper-sock-dos). The socket is world-connectable (the peer uid is
// what authorizes), so a connection must never cost the helper anything it
// cannot take back:
//
//   - a peer is judged before anything of it is read (serveConn), and a
//     peer the helper won't serve gets one refusal, drained for at most two
//     seconds (refuse). One uid has at most maxRefusingPerUID of those in
//     flight; its further connections are closed without a word, so a
//     flood of them holds no more goroutines than that;
//   - at most Config.MaxConns connections are served at once (hostd holds
//     one per VM and one per base snapshot, plus pings); the next is
//     refused with CodeCapacity;
//   - an admitted peer has firstPacketWait to send its first packet (hostd
//     sends it right after connecting); after it the connection idles for
//     its VM's lifetime. While it waits it holds no buffer:
//     helperapi.ReadRequest peeks before it allocates, and reads a request
//     into helperapi.MaxRequest bytes, not the megabyte a response may be.

const (
	// maxRefusingPerUID bounds the refusals in flight for one uid.
	maxRefusingPerUID = 8
	// maxConnsExtra: Config.MaxConns defaults to MaxVMs plus this (base
	// snapshots, pings, a VM being replaced while its predecessor exits).
	maxConnsExtra = 64
	// defaultFirstPacket is how long an admitted peer may take to send
	// its first packet.
	defaultFirstPacket = 10 * time.Second
)

// maxConns is the cap on connections served at once.
func (s *Server) maxConns() int {
	if s.cfg.MaxConns > 0 {
		return s.cfg.MaxConns
	}
	return s.cfg.MaxVMs + maxConnsExtra
}

// firstPacketWait is how long an admitted peer may take to send its first
// packet. Tests shorten it.
func (s *Server) firstPacketWait() time.Duration {
	if s.firstPacket > 0 {
		return s.firstPacket
	}
	return defaultFirstPacket
}

// admit decides whether to serve a connection from uid/pid: ("", "") to
// serve it, counted until unadmit, else the code and message of its
// refusal. The uid is judged first, so the sandbox check (which reads
// /proc) never runs for a uid that is not allowed.
func (s *Server) admit(uid, pid int) (code, msg string) {
	if !s.allowed(uid) {
		return helperapi.CodeUnauthorized, fmt.Sprintf("uid %d may not use the microVM helper (run `sudo tw host setup --microvm` as that user)", uid)
	}
	if s.sandboxedPeer(pid) {
		return helperapi.CodeUnauthorized, "a sandboxed workload process may not use the microVM helper"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit := s.maxConns(); s.serving >= limit {
		return helperapi.CodeCapacity, fmt.Sprintf("the microVM helper is serving %d connections, its limit", limit)
	}
	s.serving++
	return "", ""
}

// unadmit ends a served connection's count.
func (s *Server) unadmit() {
	s.mu.Lock()
	s.serving--
	s.mu.Unlock()
}

// beginRefusal reports whether uid may have one more refusal in flight,
// and counts it if so; endRefusal ends it.
func (s *Server) beginRefusal(uid int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refusing[uid] >= maxRefusingPerUID {
		return false
	}
	if s.refusing == nil {
		s.refusing = map[int]int{}
	}
	s.refusing[uid]++
	return true
}

func (s *Server) endRefusal(uid int) {
	s.mu.Lock()
	if s.refusing[uid]--; s.refusing[uid] <= 0 {
		delete(s.refusing, uid)
	}
	s.mu.Unlock()
}
