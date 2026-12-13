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
	"time"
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

// TestCallAnswerBounded (#1107): session.call talks to the jailed
// Firecracker's API socket, and a VMM compromised from the guest writes
// the answer. The helper reads at most apiAnswerMax bytes of it, and its
// error quotes at most apiExcerptMax bytes, escaped (termsafe): none of
// the VMM's control characters, bidi controls or invalid UTF-8 reach
// hostd's log or tw, and neither does an answer of megabytes. The fake API
// socket is in a temp chroot, dialled the way the helper dials
// Firecracker's (dialJailSock).
func TestCallAnswerBounded(t *testing.T) {
	t.Parallel()
	chroot := t.TempDir()
	hostile := "\x1b[2J\x1b]0;pwned\x07 \u202eevil\u202c\r\nforged: line\x00\x7f\u009b\xff"
	huge := bytes.Repeat([]byte("A"), 16<<20)
	answers := map[string]struct {
		status int
		body   []byte
	}{
		"/fine":     {400, []byte(`{"fault_message":"Invalid drive id"}` + "\n")},
		"/hostile":  {400, []byte(`{"fault_message":"` + hostile + `"}`)},
		"/huge":     {400, append([]byte(hostile), huge...)},
		"/huge-ok":  {200, huge},
		"/no-entry": {204, nil},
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
		w.WriteHeader(a.status)
		w.Write(a.body) // fails once the helper hangs up
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	var read atomic.Int64
	sess := &session{chroot: chroot, jailID: os.Getuid()}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialJailSock(ctx, sess.chroot, "api.sock", sess.jailID)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	sess.api = &http.Client{Timeout: 30 * time.Second, Transport: countingRT{tr, &read}}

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
}
