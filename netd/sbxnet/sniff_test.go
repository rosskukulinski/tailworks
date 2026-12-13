package sbxnet

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"time"
)

// TestSniffSNI: sniff returns a ClientHello's server_name when it is a
// DNS host name and "" when it is not (issue #945). serveTLS mints the
// guest a leaf certificate for the name and matches intercepts against
// it, so a name sbxnet would never resolve must not get that far; before
// this check a guest could have a certificate minted for any ASCII string
// and fill the proxy's leaf cache with 64 KiB names.
func TestSniffSNI(t *testing.T) {
	long := strings.Repeat("a", 253)
	for _, c := range []struct{ name, want string }{
		{"example.com", "example.com"},
		{"Example.COM", "Example.COM"},
		{"xn--bcher-kva.example", "xn--bcher-kva.example"},
		{"under_score.example", "under_score.example"},
		{long, long},
		{"", ""},
		{"192.0.2.1", ""}, // crypto/tls sends no server_name for an IP
		{"a b", ""},
		{"exa\x00mple.com", ""},
		{"*.example.com", ""},
		{"münchen.example", ""},
		{"a/b.example", ""},
		{"a..example", ""},
		{long + "a", ""},
	} {
		hello, err := clientHello(c.name)
		if err != nil {
			t.Fatal(err)
		}
		got, replay, _, err := runSniff(hello, 0)
		if err != nil || got != c.want || !bytes.Equal(replay, hello) {
			t.Errorf("ServerName %q: sniff returned %q, %d replay bytes, %v; want %q and the %d-byte hello", c.name, got, len(replay), err, c.want, len(hello))
		}
	}
	// Names crypto/tls's client never sends, patched into a real hello.
	hello, err := clientHello("example.com")
	if err != nil {
		t.Fatal(err)
	}
	swap := func(to string) []byte { return bytes.Replace(bytes.Clone(hello), []byte("example.com"), []byte(to), 1) }
	if got, _, _, err := runSniff(swap("192.0.2.111"), 0); err != nil || got != "192.0.2.111" {
		t.Errorf("an IPv4 literal server_name: %q %v, want it kept (ca.leaf puts it in the certificate as an address)", got, err)
	}
	if got, _, _, err := runSniff(swap("exa\"mple.c)"), 0); err != nil || got != "" {
		t.Errorf("a server_name with punctuation: %q %v, want \"\"", got, err)
	}
	if _, _, _, err := runSniff(swap("example.co."), 0); err == nil {
		t.Error("a server_name with a trailing dot was sniffed; crypto/tls refuses it")
	}
}

// TestSniffReadsOnlyTheHello: with a complete ClientHello on the wire and
// nothing after it, sniff returns at once with exactly those bytes read:
// it never waits for bytes a ClientHello does not need. The 5 s bound is
// the behaviour under test (sniff's own read deadline is 30 s).
func TestSniffReadsOnlyTheHello(t *testing.T) {
	hello, err := clientHello("example.com")
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go c2.Write(hello) // and stays open
	cc := &countConn{Conn: c1}
	type result struct {
		sni    string
		replay []byte
		err    error
	}
	ch := make(chan result, 1)
	go func() {
		sni, replay, err := sniff(cc)
		ch <- result{sni, replay, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil || r.sni != "example.com" || !bytes.Equal(r.replay, hello) || cc.n != len(hello) {
			t.Fatalf("sniff: %q, %d replay bytes, %d read, %v; want example.com and the %d-byte hello", r.sni, len(r.replay), cc.n, r.err, len(hello))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sniff did not return after a complete ClientHello: it waits for more bytes")
	}
}
