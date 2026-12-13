package sbxnet

// Fuzz harnesses for sniff, the TLS ClientHello reader of the sandbox
// egress proxy (security/audit-2026-12/fuzzing.md, ws-fuzzing; issue
// #945). A container guest is hostile tenant code (THREAT-MODEL.md B1):
// the first bytes it sends on a TLS flow are read by sniff inside tw-hostd
// before anything else sees them, then replayed to the intercepting TLS
// server or spliced to the internet. Oracles:
//
//   - sniff never panics on any bytes, and never waits for bytes a complete
//     ClientHello does not need (TestSniffReadsOnlyTheHello);
//   - every byte it read comes back for replay, measured under it rather
//     than by its own record, so the real server sees the whole hello;
//   - when it reports a ClientHello, an independent parser of the record
//     and handshake layout (RFC 5246 §6.2.1 and §7.4.1.2, RFC 6066 §3)
//     agrees on the server_name, and a ClientHello crypto/tls's own client
//     builds is always recognised with the name the client sent;
//   - the name it returns is a DNS host name or empty. Before this harness
//     sniff returned the server_name as sent, and serveTLS minted the
//     guest a leaf certificate for it and matched intercepts against it
//     (fixed in sniff; TestSniffSNI).
//
// A ClientHello is 1.5 KiB and Go's byte-slice minimizer is quadratic in
// the input length, so a campaign with the default -fuzzminimizetime spends
// its whole budget minimizing the first interesting inputs and reports no
// progress: run these targets with -fuzzminimizetime=0 (or the 10 s the
// fuzzing report's §2.4 proposes for every target).

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// clientHello is the ClientHello flight crypto/tls's client sends for
// ServerName name: the complete handshake record(s) and nothing else.
func clientHello(name string) ([]byte, error) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go func() {
		tc := tls.Client(c1, &tls.Config{ServerName: name, InsecureSkipVerify: true})
		tc.Handshake() // fails once c2 closes
		c1.Close()
	}()
	c2.SetReadDeadline(time.Now().Add(5 * time.Second))
	var flight, hs []byte
	for {
		hdr := make([]byte, 5)
		if _, err := io.ReadFull(c2, hdr); err != nil {
			return nil, fmt.Errorf("record header: %v", err)
		}
		body := make([]byte, int(hdr[3])<<8|int(hdr[4]))
		if _, err := io.ReadFull(c2, body); err != nil {
			return nil, fmt.Errorf("record body: %v", err)
		}
		flight = append(flight, hdr...)
		flight = append(flight, body...)
		hs = append(hs, body...)
		if len(hs) >= 4 && len(hs) >= 4+(int(hs[1])<<16|int(hs[2])<<8|int(hs[3])) {
			return flight, nil
		}
	}
}

// sniName is the server_name crypto/tls's client sends for a ServerName
// (its hostnameInSNI): no name for an IP literal, trailing dots dropped,
// anything else as given.
func sniName(name string) string {
	host := name
	if len(host) > 0 && host[0] == '[' && host[len(host)-1] == ']' {
		host = host[1 : len(host)-1]
	}
	if i := strings.LastIndex(host, "%"); i > 0 {
		host = host[:i]
	}
	if net.ParseIP(host) != nil {
		return ""
	}
	return strings.TrimRight(name, ".")
}

// byteReader reads the length-prefixed vectors of the TLS presentation
// language; a short read sets err and every later read returns nothing.
type byteReader struct {
	b   []byte
	err bool
}

func (r *byteReader) take(n int) []byte {
	if r.err || len(r.b) < n {
		r.err = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *byteReader) uint(n int) int {
	v := 0
	for _, c := range r.take(n) {
		v = v<<8 | int(c)
	}
	return v
}

func (r *byteReader) vec(n int) []byte { return r.take(r.uint(n)) }

// refClientHello is an independent reading of the bytes at the start of b
// as TLS handshake records (RFC 5246 §6.2.1) carrying one ClientHello
// (§7.4.1.2) with a server_name extension (RFC 6066 §3). ok is false when
// b does not hold a complete ClientHello; used is how many bytes of b the
// records took; sni is "" when there is no host_name. It accepts
// everything crypto/tls accepts and more (it ignores duplicate or empty
// names, a trailing dot, ECH, cipher list parity), so whenever sniff
// reports a ClientHello this parser must agree with it on the name.
func refClientHello(b []byte) (sni string, used int, ok bool) {
	var hs []byte
	for {
		if len(hs) >= 4 {
			n := int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3])
			if n > 65536 { // crypto/tls maxHandshake
				return "", 0, false
			}
			if len(hs) >= 4+n {
				hs = hs[:4+n]
				break
			}
		}
		if len(b) < 5 || b[0] != 0x16 || b[1] >= 0x10 {
			return "", 0, false
		}
		n := int(b[3])<<8 | int(b[4])
		if n > 16384+2048 || len(b) < 5+n {
			return "", 0, false
		}
		hs = append(hs, b[5:5+n]...)
		b = b[5+n:]
		used += 5 + n
	}
	if hs[0] != 1 { // not a ClientHello
		return "", 0, false
	}
	r := byteReader{b: hs[4:]}
	r.take(2 + 32) // legacy_version, random
	r.vec(1)       // session_id
	r.vec(2)       // cipher_suites
	r.vec(1)       // compression_methods
	if r.err {
		return "", 0, false
	}
	if len(r.b) == 0 {
		return "", used, true // no extensions
	}
	exts := byteReader{b: r.vec(2)}
	if r.err || len(r.b) != 0 {
		return "", 0, false
	}
	for len(exts.b) > 0 {
		typ := exts.uint(2)
		data := byteReader{b: exts.vec(2)}
		if exts.err {
			return "", 0, false
		}
		if typ != 0 {
			continue
		}
		names := byteReader{b: data.vec(2)}
		if data.err {
			return "", 0, false
		}
		for len(names.b) > 0 {
			nt := names.uint(1)
			name := names.vec(2)
			if names.err {
				return "", 0, false
			}
			if nt == 0 && sni == "" {
				sni = string(name)
			}
		}
	}
	return sni, used, true
}

// countConn counts the bytes read from the connection under sniff.
type countConn struct {
	net.Conn
	n int
}

func (c *countConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n += n
	return n, err
}

// runSniff feeds data to sniff over a net.Pipe in two writes split at off,
// then closes the writer, so a truncated input ends in EOF rather than in
// sniff's 30 s deadline. consumed is what sniff read from the connection.
func runSniff(data []byte, off int) (sni string, replay []byte, consumed int, err error) {
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c2.Close()
		if off > 0 {
			if _, err := c2.Write(data[:off]); err != nil {
				return
			}
		}
		if off < len(data) {
			c2.Write(data[off:])
		}
	}()
	cc := &countConn{Conn: c1}
	sni, replay, err = sniff(cc)
	c1.Close() // frees a writer sniff stopped reading from
	<-done
	return sni, replay, cc.n, err
}

// hostName: is s a DNS host name as sbxnet resolves them (validHostName,
// which also takes '_'): labels of letters, digits, '-' and '_', none
// empty, at most 253 bytes in all.
func hostName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

// sniffKeeps is sniff's rule for the server_name it returns: a host name
// (hostName), not a wildcard pattern. The differential oracles expect ""
// for every other name.
func sniffKeeps(name string) bool { return hostName(name) && !strings.HasPrefix(name, "*.") }

// patchSNI swaps the server_name inside a real ClientHello for one of the
// same length, for names crypto/tls's client will not send.
func patchSNI(f *testing.F, hello []byte, from, to string) []byte {
	if len(from) != len(to) || bytes.Count(hello, []byte(from)) != 1 {
		f.Fatalf("patchSNI(%q, %q): need one occurrence and equal lengths", from, to)
	}
	return bytes.Replace(bytes.Clone(hello), []byte(from), []byte(to), 1)
}

// reframe splits a one-record ClientHello into two handshake records at
// byte at of the handshake message.
func reframe(hello []byte, at int) []byte {
	body := hello[5:]
	rec := func(b []byte) []byte {
		return append([]byte{0x16, hello[1], hello[2], byte(len(b) >> 8), byte(len(b))}, b...)
	}
	return append(rec(body[:at]), rec(body[at:])...)
}

// FuzzSniff: on any bytes, sniff never panics; when it fails it returns no
// name and no replay; when it reports a ClientHello, the bytes start with
// a handshake record, the replay is exactly what it read, it read the
// whole hello, and the name is the hello's server_name (when that is a
// host name, else empty) as the reference parser reads it.
func FuzzSniff(f *testing.F) {
	hello, err := clientHello("example.com")
	if err != nil {
		f.Fatal(err)
	}
	noSNI, _ := clientHello("")
	ipSNI, _ := clientHello("192.0.2.1")
	f.Add(hello, uint8(0))
	f.Add(hello, uint8(128))
	f.Add(noSNI, uint8(0))
	f.Add(ipSNI, uint8(0))
	f.Add(hello[:len(hello)-7], uint8(0))
	f.Add(hello[:5], uint8(0))
	f.Add(hello[:3], uint8(0))
	f.Add(append(bytes.Clone(hello), []byte("GET / HTTP/1.1\r\n\r\n")...), uint8(0))
	f.Add(reframe(hello, 10), uint8(0))
	f.Add(reframe(hello, 10), uint8(100))
	f.Add(patchSNI(f, hello, "example.com", "exa mple\x00om"), uint8(0)) // not a host name
	f.Add(patchSNI(f, hello, "example.com", "example.co."), uint8(0))    // trailing dot: crypto/tls refuses it
	f.Add(patchSNI(f, hello, "example.com", "EXAMPLE.COM"), uint8(0))
	f.Add(patchSNI(f, hello, "example.com", "192.0.2.111"), uint8(0))
	f.Add([]byte{0x16, 0x03, 0x01, 0xff, 0xff, 1}, uint8(0))          // declared length past the maximum
	f.Add([]byte{0x16, 0x03, 0x01, 0x00, 0x00}, uint8(0))             // an empty handshake record
	f.Add([]byte{0x16, 0x03, 0x01, 0x00, 0x04, 2, 0, 0, 0}, uint8(0)) // a ServerHello
	f.Add([]byte{0x15, 0x03, 0x01, 0x00, 0x02, 2, 40}, uint8(0))      // an alert first
	f.Add([]byte{0x80, 0x2e, 0x01}, uint8(0))                         // SSLv2
	f.Add([]byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n"), uint8(0))
	f.Add([]byte{}, uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, split uint8) {
		off := int(split) * len(data) / 256
		got, replay, consumed, err := runSniff(data, off)
		if err != nil {
			if got != "" || replay != nil {
				t.Fatalf("sniff failed (%v) yet returned name %q and %d replay bytes", err, got, len(replay))
			}
			if ref, _, ok := refClientHello(data); ok {
				// crypto/tls checks more than the layout (duplicate or
				// empty names, a trailing dot, ECH, lengths): a note, not a
				// finding.
				t.Logf("a ClientHello by layout (server_name %q) was not sniffed: %v", ref, err)
			}
			return
		}
		if len(data) == 0 || data[0] != 0x16 {
			t.Fatalf("sniff found a ClientHello in %x, which does not start with a handshake record", data)
		}
		if !bytes.Equal(replay, data[:consumed]) {
			t.Fatalf("the replay is not the %d bytes read: replay %x, read %x", consumed, replay, data[:consumed])
		}
		ref, used, ok := refClientHello(data)
		if !ok {
			t.Fatalf("sniff found a ClientHello (name %q) where the reference parser reads none: %x", got, data)
		}
		if consumed < used {
			t.Fatalf("sniff read %d bytes of a %d-byte ClientHello: the replay would hand the server a truncated hello", consumed, used)
		}
		if !sniffKeeps(ref) {
			ref = ""
		}
		if got != ref {
			t.Fatalf("sniff returned %q, the ClientHello carries server_name %q", got, ref)
		}
		if got != "" && !hostName(got) {
			t.Fatalf("sniff returned %q, which is not a host name", got)
		}
	})
}

// FuzzSniffHello: a ClientHello crypto/tls's client builds for any
// ServerName, followed by anything, is always sniffed, with exactly the
// server_name the client sent when that is a host name and "" otherwise,
// the whole hello read and every byte read replayed. The reference parser
// is held to crypto/tls's documented client behaviour on the way.
func FuzzSniffHello(f *testing.F) {
	f.Add("example.com", []byte{}, uint8(0))
	f.Add("example.com", []byte("GET / HTTP/1.1\r\n\r\n"), uint8(200))
	f.Add("", []byte{}, uint8(0))
	f.Add("192.0.2.1", []byte{}, uint8(0))
	f.Add("[2001:db8::1]", []byte{}, uint8(0))
	f.Add("fe80::1%eth0", []byte{}, uint8(0))
	f.Add("a b", []byte{}, uint8(0))
	f.Add("exa\x00mple.com", []byte{}, uint8(0))
	f.Add("*.example.com", []byte{}, uint8(0))
	f.Add("münchen.example", []byte{}, uint8(0))
	f.Add("example.com.", []byte{}, uint8(0))
	f.Add("xn--bcher-kva.example", []byte{}, uint8(0))
	f.Add("under_score.example", []byte{}, uint8(0))
	f.Add(strings.Repeat("a", 254), []byte{}, uint8(0))
	f.Add("\"), (name = \"x", []byte{}, uint8(0))
	f.Fuzz(func(t *testing.T, name string, trailer []byte, split uint8) {
		if len(name) > 1024 {
			return // host names end at 253 bytes; longer ones only cost time here
		}
		hello, err := clientHello(name)
		if err != nil {
			t.Fatalf("crypto/tls built no ClientHello for %q: %v", name, err)
		}
		sent, used, ok := refClientHello(hello)
		if !ok || used != len(hello) {
			t.Fatalf("the reference parser does not read crypto/tls's own ClientHello for %q (ok %v, %d of %d bytes)", name, ok, used, len(hello))
		}
		if want := sniName(name); sent != want {
			t.Fatalf("the reference parser reads server_name %q from crypto/tls's ClientHello for %q, want %q", sent, name, want)
		}
		data := append(bytes.Clone(hello), trailer...)
		off := int(split) * len(data) / 256
		got, replay, consumed, err := runSniff(data, off)
		if err != nil {
			t.Fatalf("a ClientHello crypto/tls built for %q was not sniffed: %v", name, err)
		}
		want := sent
		if !sniffKeeps(want) {
			want = ""
		}
		if got != want {
			t.Fatalf("sniff returned %q for a ClientHello with server_name %q, want %q", got, sent, want)
		}
		if got != "" && !hostName(got) {
			t.Fatalf("sniff returned %q, which is not a host name", got)
		}
		if consumed < len(hello) {
			t.Fatalf("sniff read %d of the %d-byte ClientHello", consumed, len(hello))
		}
		if !bytes.Equal(replay, data[:consumed]) {
			t.Fatalf("the replay is not the %d bytes read: replay %x, read %x", consumed, replay, data[:consumed])
		}
	})
}
