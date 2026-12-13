package proto_test

// Fuzz harnesses for the guest ⇄ host wire formats (THREAT-MODEL.md B1:
// after a V8 escape or a container breakout the guest is hostile, and
// hostd parses what it sends; issue #937): the exec stream's 5-byte frames
// and the NDJSON control messages. Oracles: ReadFrame never panics,
// refuses a frame over MaxFrame on its header alone (no payload read, no
// allocation), consumes exactly one frame and reads back what WriteFrame
// wrote; a Msg decodes from any line without panic, re-encodes to one line
// (the channel is newline-delimited) and that line is a fixed point.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

func frame(kind byte, p []byte) []byte {
	var b bytes.Buffer
	proto.WriteFrame(&b, kind, p)
	return b.Bytes()
}

// FuzzReadFrame: on any bytes, ReadFrame returns the frame its header
// declares (the kind, exactly n payload bytes) and consumes nothing past
// it; a header declaring more than MaxFrame is refused after the header
// alone; a payload shorter than declared is an error. It never panics.
func FuzzReadFrame(f *testing.F) {
	f.Add(frame(proto.FrameStdout, []byte("hello")))
	f.Add(append(frame(proto.FrameStderr, []byte("e")), frame(proto.FrameExit, []byte{0, 0, 0, 7})...))
	f.Add(frame(proto.FrameExit, []byte{0xff, 0xff, 0xff, 0xff}))
	f.Add(frame(proto.FrameStdinEOF, nil))
	f.Add([]byte{proto.FrameStdout, 0xff, 0xff, 0xff, 0xff}) // 4 GiB declared
	f.Add([]byte{proto.FrameStdout, 0, 0x10, 0, 1})          // MaxFrame+1 declared, no payload
	f.Add([]byte{proto.FrameStdout, 0, 0x10, 0, 0})          // MaxFrame declared, no payload
	f.Add([]byte{9, 0, 0, 0, 2, 'x'})                        // unknown kind, short payload
	f.Add([]byte{})
	f.Add([]byte{1, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := bytes.NewReader(data)
		kind, p, err := proto.ReadFrame(r)
		consumed := len(data) - r.Len()
		if len(data) < 5 {
			if err == nil {
				t.Fatalf("read a frame from %d bytes: kind %d, %d payload bytes", len(data), kind, len(p))
			}
			return
		}
		n := int(binary.BigEndian.Uint32(data[1:5]))
		switch {
		case n > proto.MaxFrame:
			if err == nil {
				t.Fatalf("accepted a frame declaring %d bytes (MaxFrame %d)", n, proto.MaxFrame)
			}
			if consumed != 5 {
				t.Fatalf("refused a %d-byte frame after consuming %d bytes (want the 5-byte header only)", n, consumed)
			}
		case len(data)-5 < n:
			if err == nil {
				t.Fatalf("read a %d-byte frame out of %d payload bytes", n, len(data)-5)
			}
		default:
			if err != nil {
				t.Fatalf("refused a well-formed %d-byte frame: %v", n, err)
			}
			if kind != data[0] || len(p) != n || !bytes.Equal(p, data[5:5+n]) {
				t.Fatalf("frame kind %d payload %q, want kind %d payload %q", kind, p, data[0], data[5:5+n])
			}
			if consumed != 5+n {
				t.Fatalf("consumed %d bytes of a %d-byte frame", consumed, 5+n)
			}
		}
	})
}

// FuzzFrameRoundTrip: ReadFrame(WriteFrame(kind, p)) is (kind, p) for any
// payload within MaxFrame, two frames back to back are read apart intact
// (the framing is self-delimiting), and a payload over MaxFrame, which
// WriteFrame does not refuse, is refused by the reader.
func FuzzFrameRoundTrip(f *testing.F) {
	f.Add(byte(proto.FrameStdout), []byte("x"), byte(proto.FrameExit), []byte{0, 0, 0, 1})
	f.Add(byte(0), []byte{}, byte(255), []byte{})
	f.Add(byte(proto.FrameStderr), bytes.Repeat([]byte("y"), 70000), byte(proto.FrameStdin), []byte("z"))
	f.Add(byte(proto.FrameStdout), bytes.Repeat([]byte("m"), proto.MaxFrame+1), byte(proto.FrameExit), []byte{0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, k1 byte, p1 []byte, k2 byte, p2 []byte) {
		var b bytes.Buffer
		if err := proto.WriteFrame(&b, k1, p1); err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteFrame(&b, k2, p2); err != nil {
			t.Fatal(err)
		}
		r := bytes.NewReader(b.Bytes())
		for i, want := range []struct {
			k byte
			p []byte
		}{{k1, p1}, {k2, p2}} {
			k, p, err := proto.ReadFrame(r)
			if len(want.p) > proto.MaxFrame {
				if err == nil {
					t.Fatalf("frame %d: a %d-byte payload was read (MaxFrame %d)", i, len(p), proto.MaxFrame)
				}
				return
			}
			if err != nil || k != want.k || !bytes.Equal(p, want.p) {
				t.Fatalf("frame %d: got kind %d, %d bytes, %v; want kind %d, %d bytes", i, k, len(p), err, want.k, len(want.p))
			}
		}
		if r.Len() != 0 {
			t.Fatalf("%d bytes left after two frames", r.Len())
		}
	})
}

// FuzzMsg: a control-channel line decodes into a Msg without panic; a Msg
// re-encodes to one line (no raw newline: the channel is newline-delimited
// and a line break would forge a second message), decoding that line and
// encoding again gives the same bytes (a fixed point, so a message hostd
// relays or logs is stable), and HelloProto is never below 1.
func FuzzMsg(f *testing.F) {
	for _, s := range []string{
		`{"type":"hello","token":"t","proto":1,"guestVersion":"0.7.0"}`,
		`{"type":"boot","uptimeMs":120,"stages":{"init":1.5,"net":20}}`,
		`{"type":"ready","stages":{"healthy":300}}`,
		`{"type":"resp","id":7,"error":"unknown op fsbench"}`,
		`{"type":"resp","id":7,"error":"unknown op "}`,
		`{"op":"exec","id":1,"exec":"e1","token":"s","execSpec":{"argv":["sh"],"pty":true,"cols":80,"rows":24}}`,
		`{"type":"stream","exec":"e1","token":"s"}`,
		`{"op":"chunk","data":"AAEC","offset":0,"total":3}`,
		`{"op":"load","load":{"size":3,"sha256":"ab","entropy":"AA==","bootId":"b","ctlToken":"t"}}`,
		`{"type":"ident","ident":{"unixNano":1,"random":"AQ=="}}`,
		`{"type":"log","text":"\u001b[2J\u202e\u2028"}`,
		`{"type":"probe","targets":["a:1"],"results":[{"target":"a:1","result":"refused","ms":3}]}`,
		`{"type":"resp","stats":{"memTotalKB":1},"bench":{"n":1},"state":{"/x":2},"found":[""]}`,
		`{"type":1}`, `[]`, `null`, ``, `{"type":"x"`,
		`{"type":"ready","type":"boot"}`,
		`{"stages":{"a":1e400}}`,
		`{"id":9223372036854775808}`,
		`{"uptimeMs":-0}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		var m proto.Msg
		if json.Unmarshal(line, &m) != nil {
			return
		}
		if m.HelloProto() < 1 {
			t.Fatalf("HelloProto %d for %s", m.HelloProto(), line)
		}
		if want := strings.HasPrefix(m.Error, "unknown op ") && len(m.Error) > len("unknown op "); proto.UnknownOp(m) != want {
			t.Fatalf("UnknownOp %v for error %q", proto.UnknownOp(m), m.Error)
		}
		b1, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("a decoded Msg does not re-encode: %v (%s)", err, line)
		}
		if bytes.ContainsAny(b1, "\n\r") {
			t.Fatalf("a re-encoded Msg is not one line: %q", b1)
		}
		var m2 proto.Msg
		if err := json.Unmarshal(b1, &m2); err != nil {
			t.Fatalf("hostd's own encoding does not decode: %v (%s)", err, b1)
		}
		b2, err := json.Marshal(m2)
		if err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("encode∘decode is not a fixed point (%v):\n%s\n%s", err, b1, b2)
		}
	})
}
