package gen_test

// Fuzz harnesses for what hostd parses and verifies from tenant code's
// workerd on the egress and host-API sockets (THREAT-MODEL.md B1, B3):
// the CONNECT tunnel preamble (ADR-052), the facet egress MAC (RT-04,
// RT-05) and the create ticket (RT3-06/07). Oracles: a bounded line reader
// that never over-reads, and MACs and tickets that verify only when
// produced under the instance key for exactly those fields.

import (
	"bufio"
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// FuzzReadConnectLine: never panics, never accepts a line over
// MaxConnectLine, and leaves the bytes after the first newline unread
// (they are the tunnel's payload).
func FuzzReadConnectLine(f *testing.F) {
	f.Add([]byte(`{"v":1,"token":"t"}` + "\n" + "payload"))
	f.Add([]byte(`{"v":1,` + "\n"))
	f.Add(bytes.Repeat([]byte("x"), gen.MaxConnectLine+1))
	f.Add([]byte("\n\n"))
	f.Add([]byte{})
	f.Add([]byte(`{"v":1,"class":"` + strings.Repeat("a", 4000) + `"}` + "\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		br := bufio.NewReader(bytes.NewReader(data))
		var p gen.ConnectPreamble
		err := gen.ReadConnectLine(br, &p)
		nl := bytes.IndexByte(data, '\n')
		if err == nil {
			if nl < 0 {
				t.Fatalf("accepted a line without a newline: %q", data)
			}
			if nl+1 > gen.MaxConnectLine {
				t.Fatalf("accepted a %d-byte line (max %d)", nl+1, gen.MaxConnectLine)
			}
			rest, _ := br.Peek(br.Buffered())
			if !bytes.Equal(rest, data[nl+1:min(len(data), nl+1+len(rest))]) {
				t.Fatalf("the reader consumed payload bytes after the line")
			}
		}
	})
}

// FuzzVerifyTicket: a ticket verifies iff it is the ticket hostd issued
// under the same root for the same trace within its lifetime; any change
// to the ticket, the root or the clock outside the window refuses it.
func FuzzVerifyTicket(f *testing.F) {
	now := time.Unix(1_765_000_000, 0)
	f.Add("deadbeefdeadbeefdeadbeefdeadbeef", "0123456789abcdef0123456789abcdef", int64(0), 3, byte(1))
	f.Add("k", "trace", int64(gen.TicketTTL.Milliseconds()+60_001), 20, byte(0x80))
	f.Add("", "t", int64(0), 0, byte(1))
	f.Add("k", "", int64(0), 0, byte(1))
	f.Add("k", "a.b", int64(0), 0, byte(1))
	f.Fuzz(func(t *testing.T, root, traceID string, skewMs int64, idx int, x byte) {
		tk := gen.CreateTicket(root, traceID, now)
		if root == "" {
			if tk != "" {
				t.Fatalf("a ticket without a key: %q", tk)
			}
			if _, ok := gen.VerifyTicket(root, "v1.1.t.x", now); ok {
				t.Fatal("verified a ticket with no key")
			}
			return
		}
		got, ok := gen.VerifyTicket(root, tk, now)
		if len(tk) > 256 {
			// VerifyTicket bounds a ticket at 256 bytes; hostd's trace IDs
			// are 32 hex digits, so its own tickets are far shorter.
			if ok {
				t.Fatalf("an over-long ticket (%d bytes) verified", len(tk))
			}
			return
		}
		if strings.Contains(traceID, ".") || traceID == "" {
			if ok {
				t.Fatalf("a trace ID with a dot or empty verified: %q -> %q", traceID, got)
			}
		} else if !ok || got != traceID {
			t.Fatalf("hostd's own ticket %q for %q does not verify: %q %v", tk, traceID, got, ok)
		}
		// Clock: outside the window it is refused.
		late := now.Add(time.Duration(skewMs)*time.Millisecond + gen.TicketTTL + time.Millisecond)
		if _, ok := gen.VerifyTicket(root, tk, late); ok && skewMs >= 0 {
			t.Fatalf("an expired ticket verified at +%v", late.Sub(now))
		}
		// Another key never verifies it.
		if _, ok := gen.VerifyTicket(root+"x", tk, now); ok {
			t.Fatalf("ticket %q verified under another key", tk)
		}
		// Any byte change refuses it (unless the change lands in the trace
		// ID, which is not MAC'd by value... it is: exp and traceID are both covered).
		if x != 0 && len(tk) > 0 {
			b := []byte(tk)
			i := ((idx % len(b)) + len(b)) % len(b)
			b[i] ^= x
			if got2, ok := gen.VerifyTicket(root, string(b), now); ok && string(b) != tk {
				t.Fatalf("mutated ticket %q (byte %d xor %#x) verified as trace %q", b, i, x, got2)
			}
		}
	})
}

// FuzzVerifyEgress: the facet egress MAC verifies only for the (class,
// name, method, URL, ts, nonce) it was computed over under the per-object
// key derived from the instance root; any change, or a replayed nonce,
// refuses it.
func FuzzVerifyEgress(f *testing.F) {
	now := time.Unix(1_765_000_000, 0)
	f.Add("root", "Room", "a b/c", "GET", "https://example.com/x?y=1", int64(0), "n1", 4, byte(1))
	f.Add("root", "Room", "", "CONNECT", "example.com:443", int64(-60_000), "n2", 0, byte(0))
	f.Add("", "Room", "x", "GET", "https://e/", int64(0), "", 0, byte(1))
	f.Fuzz(func(t *testing.T, root, class, name, method, rawURL string, skewMs int64, nonce string, idx int, x byte) {
		ts := strconv.FormatInt(now.Add(time.Duration(skewMs)*time.Millisecond).UnixMilli(), 10)
		key := gen.ObjectMACKey(root, class, name)
		mac := gen.ComputeMAC(key, class, name, method, rawURL, ts, nonce)
		h := http.Header{}
		h.Set(gen.HeaderClass, class)
		h.Set(gen.HeaderName, strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(name, "%", "%25"), "/", "%2F"), " ", "%20"))
		h.Set(gen.HeaderTS, ts)
		h.Set(gen.HeaderNonce, nonce)
		h.Set(gen.HeaderMAC, mac)
		c, n, ok := gen.VerifyEgress(root, h, method, rawURL, now)
		within := skewMs >= -gen.MACSkew.Milliseconds() && skewMs <= gen.MACSkew.Milliseconds()
		complete := class != "" && name != "" && nonce != "" && len(nonce) <= 128
		// http.Header.Set canonicalizes and trims nothing, but a value with
		// CR/LF would never arrive; Get returns it as set.
		if ok != (within && complete) {
			t.Fatalf("VerifyEgress ok=%v for class=%q name=%q nonce=%q skew=%dms (want %v)", ok, class, name, nonce, skewMs, within && complete)
		}
		if ok && (c != class || n != name) {
			t.Fatalf("VerifyEgress attributed to %q/%q, want %q/%q", c, n, class, name)
		}
		if !ok {
			return
		}
		// Replay: the same nonce within the window is refused once seen.
		var seen gen.NonceCache
		if _, _, ok := gen.VerifyEgressOnce(root, h, method, rawURL, now, &seen); !ok {
			t.Fatal("first use refused")
		}
		if _, _, ok := gen.VerifyEgressOnce(root, h, method, rawURL, now, &seen); ok {
			t.Fatal("replayed nonce accepted")
		}
		// A different destination, method or sibling object never verifies.
		if _, _, ok := gen.VerifyEgress(root, h, method, rawURL+"x", now); ok {
			t.Fatal("MAC verified for another URL")
		}
		if _, _, ok := gen.VerifyEgress(root, h, method+"X", rawURL, now); ok {
			t.Fatal("MAC verified for another method")
		}
		h2 := h.Clone()
		h2.Set(gen.HeaderName, h.Get(gen.HeaderName)+"x")
		if _, _, ok := gen.VerifyEgress(root, h2, method, rawURL, now); ok {
			t.Fatal("MAC verified for a sibling object (RT-04)")
		}
		if x != 0 {
			b := []byte(mac)
			i := ((idx % len(b)) + len(b)) % len(b)
			b[i] ^= x
			h3 := h.Clone()
			h3.Set(gen.HeaderMAC, string(b))
			if _, _, ok := gen.VerifyEgress(root, h3, method, rawURL, now); ok && string(b) != mac {
				t.Fatalf("mutated MAC verified")
			}
		}
	})
}
