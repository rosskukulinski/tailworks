//go:build linux

package helper

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/termsafe"
)

// countingRT counts the answer bytes read through it into n.
type countingRT struct {
	rt http.RoundTripper
	n  *atomic.Int64
}

func (c countingRT) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.rt.RoundTrip(r)
	if err == nil {
		resp.Body = countedBody{resp.Body, c.n}
	}
	return resp, err
}

type countedBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (b countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}

// countedConn counts the bytes read from a connection into n: headers
// and body, as they come off the socket.
type countedConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// TestCallAnswerBounded (#1107): session.call talks to the jailed
// Firecracker's API socket, and a VMM compromised from the guest writes
// the answer. The helper reads at most apiAnswerMax bytes of its headers
// and of its body, and its error quotes at most apiExcerptMax bytes of the
// answer, or of net/http's error about a malformed one, escaped
// (termsafe): none of the VMM's control characters, bidi controls or
// invalid UTF-8 reach hostd's log or tw, and neither does an answer of
// megabytes. The fake API socket is in a temp chroot, dialled by the
// helper's own client (apiClient, dialJailSock).
func TestCallAnswerBounded(t *testing.T) {
	t.Parallel()
	chroot := t.TempDir()
	hostile := "\x1b[2J\x1b]0;pwned\x07 \u202eevil\u202c\r\nforged: line\x00\x7f\u009b\xff"
	huge := bytes.Repeat([]byte("A"), 16<<20)
	answers := map[string]struct {
		status int
		body   []byte
		raw    string // the whole answer, as written: status line, headers and all
	}{
		"/fine":     {status: 400, body: []byte(`{"fault_message":"Invalid drive id"}` + "\n")},
		"/hostile":  {status: 400, body: []byte(`{"fault_message":"` + hostile + `"}`)},
		"/huge":     {status: 400, body: append([]byte(hostile), huge...)},
		"/huge-ok":  {status: 200, body: huge},
		"/no-entry": {status: 204},
		"/big-head": {raw: "HTTP/1.1 204 No Content\r\nX-Pad: " + strings.Repeat("A", 1<<20) + "\r\n\r\n"},
		"/bad-line": {raw: "HTTP/1.1 204 No Content\r\n" + strings.ReplaceAll(hostile, "\r\n", " ") + strings.Repeat("B", 32<<10) + "\r\n\r\n"},
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(chroot, "api.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := answers[r.URL.Path]
		if !ok {
			t.Errorf("fake API: unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if a.raw != "" {
			c, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Errorf("fake API: %v", err)
				return
			}
			defer c.Close()
			io.WriteString(c, a.raw) // fails once the helper hangs up
			return
		}
		w.WriteHeader(a.status)
		w.Write(a.body) // fails once the helper hangs up
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	var read atomic.Int64 // of an answer's body, as call reads it
	sess := &session{chroot: chroot, jailID: os.Getuid()}
	// counted is the helper's own client (apiClient), counting into read
	// and, if conn is not nil, every byte read off its connections.
	counted := func(conn *atomic.Int64) *http.Client {
		c := sess.apiClient()
		tr := c.Transport.(*http.Transport)
		t.Cleanup(tr.CloseIdleConnections)
		if conn != nil {
			dial := tr.DialContext
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				nc, err := dial(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return countedConn{nc, conn}, nil
			}
		}
		c.Transport = countingRT{tr, &read}
		return c
	}
	sess.api = counted(nil)

	call := func(path string) error {
		t.Helper()
		read.Store(0)
		err := sess.call("PUT", path, map[string]any{"drive_id": "x"})
		if n := read.Load(); n > apiAnswerMax {
			t.Errorf("%s: the helper read %d bytes of the answer, want at most %d", path, n, apiAnswerMax)
		}
		return err
	}
	// printable: nothing in s can drive a terminal or hide what it says.
	printable := func(s string) bool {
		for _, r := range s {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == utf8.RuneError ||
				r == 0x061c || r == 0x200e || r == 0x200f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x2028 || r == 0x2029 {
				return false
			}
		}
		return utf8.ValidString(s)
	}

	if err := call("/no-entry"); err != nil {
		t.Errorf("204: %v", err)
	}
	if err := call("/huge-ok"); err != nil {
		t.Errorf("200 with an answer of 16 MiB: %v", err)
	}
	if err := call("/fine"); err == nil || err.Error() != `firecracker PUT /fine: 400 {"fault_message":"Invalid drive id"}` {
		t.Errorf("Firecracker's own refusal: %v", err)
	}
	err = call("/hostile")
	if want := "firecracker PUT /hostile: 400 " + termsafe.String(`{"fault_message":"`+hostile+`"}`); err == nil || err.Error() != want {
		t.Errorf("control characters: %q, want %q", err, want)
	} else if !printable(err.Error()) || !strings.Contains(err.Error(), `\x1b[2J`) || !strings.Contains(err.Error(), `\u202e`) {
		t.Errorf("control characters: %q is not escaped", err)
	}
	err = call("/huge")
	prefix := "firecracker PUT /huge: 400 "
	if want := prefix + termsafe.String(hostile+strings.Repeat("A", apiExcerptMax-len(hostile))) + "…"; err == nil || err.Error() != want {
		t.Errorf("an answer of 16 MiB: %q, want %q", err, want)
	} else if !printable(err.Error()) || len(err.Error()) > len(prefix)+4*apiExcerptMax+len("…") {
		t.Errorf("an answer of 16 MiB: an error of %d bytes, %q", len(err.Error()), err)
	}

	// Headers: net/http reads up to 10 MiB of them by default. On a client
	// of its own, so that what net/http discards of an earlier answer after
	// call closes it (up to 256 KiB, to keep the connection) isn't counted.
	var connRead atomic.Int64
	sess.api = counted(&connRead)
	err = call("/big-head")
	if err == nil {
		t.Error("headers of 1 MiB: no error")
	} else if !printable(err.Error()) || len(err.Error()) > len("firecracker PUT /big-head: ")+4*apiExcerptMax+len("…") {
		t.Errorf("headers of 1 MiB: an error of %d bytes, %q", len(err.Error()), err)
	}
	t.Logf("headers of 1 MiB: %v", err)
	if n := connRead.Load(); n > apiAnswerMax+4<<10 {
		t.Errorf("headers of 1 MiB: the helper read %d bytes of the connection, want at most about %d", n, apiAnswerMax)
	}
	// A malformed header line: net/http's error quotes it whole, escaped by
	// %q but 32 KiB long; call's error quotes 256 bytes of that, escaped.
	err = call("/bad-line")
	prefix = "firecracker PUT /bad-line: "
	if err == nil || !strings.Contains(err.Error(), "malformed") || !strings.HasSuffix(err.Error(), "…") {
		t.Errorf("a malformed header line of 32 KiB: %q, want net/http's error, clipped", err)
	} else if !printable(err.Error()) || len(err.Error()) > len(prefix)+4*apiExcerptMax+len("…") {
		t.Errorf("a malformed header line of 32 KiB: an error of %d bytes, %q", len(err.Error()), err)
	}
	t.Logf("a malformed header line: %v", err)
}
