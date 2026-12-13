package nodecert

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now()
	p := Payload{TenantID: "tn", ObjectID: "o1", StableNodeID: "nABC", Tags: []string{"tag:sub"},
		Lim: json.RawMessage(`{"x":{"tools":["a"]}}`), ParentID: "p1", RootID: "p1", IAT: now.Unix(), EXP: now.Add(TTL).Unix()}
	c, err := Sign(priv, p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(pub, c, "nABC", now)
	if err != nil || got.ObjectID != "o1" || string(got.Lim) != `{"x":{"tools":["a"]}}` || got.V != 1 {
		t.Fatalf("verify: %v %+v", err, got)
	}
	if _, err := Verify(pub, c, "nOTHER", now); err != ErrNodeID {
		t.Fatalf("other node: %v", err)
	}
	if _, err := Verify(pub, c, "nABC", now.Add(TTL+time.Second)); err != ErrExpired {
		t.Fatalf("expired: %v", err)
	}
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := Verify(pub2, c, "nABC", now); err != ErrSignature {
		t.Fatalf("wrong key: %v", err)
	}
	// Tampered payload (lim widened) fails.
	d, _ := Decode(c)
	d.Lim = json.RawMessage(`{"x":{"tools":["a","refund"]}}`)
	b, _ := json.Marshal(d)
	tampered := b64.EncodeToString(b) + "." + c[len(c)-86:]
	if _, err := Verify(pub, tampered, "nABC", now); err != ErrSignature && err != ErrMalformed {
		t.Fatalf("tampered: %v", err)
	}
	if _, err := Verify(pub, "garbage", "", now); err != ErrMalformed {
		t.Fatalf("garbage: %v", err)
	}
}

// TestCanonicalText: the wire form is canonical. A 64-byte signature
// encodes to 86 characters whose last carries four padding bits, and
// base64 ignores line breaks, so a text that differs only there decodes to
// the same bytes under a plain decoder and would verify. decode refuses
// both as malformed, so there is exactly one text per certificate.
func TestCanonicalText(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now()
	c, err := Sign(priv, Payload{TenantID: "tn", ObjectID: "o1", StableNodeID: "nABC", IAT: now.Unix(), EXP: now.Add(TTL).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(pub, c, "nABC", now); err != nil {
		t.Fatalf("the issued text: %v", err)
	}
	// Flip a padding bit of the signature's last character: same bytes
	// under base64.RawURLEncoding, a different text.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := c[len(c)-1]
	alt := alphabet[strings.IndexByte(alphabet, last)^0x8]
	mut := c[:len(c)-1] + string(alt)
	if d, _ := base64.RawURLEncoding.DecodeString(mut[strings.IndexByte(mut, '.')+1:]); len(d) != ed25519.SignatureSize {
		t.Fatal("the mutated text no longer decodes leniently; pick another bit")
	}
	if _, err := Verify(pub, mut, "nABC", now); err != ErrMalformed {
		t.Fatalf("non-canonical text: %v, want ErrMalformed", err)
	}
	if _, err := Decode(mut[:strings.IndexByte(mut, '.')] + "1." + mut[strings.IndexByte(mut, '.')+1:]); err != ErrMalformed {
		t.Fatalf("non-canonical payload: %v, want ErrMalformed", err)
	}
	// A line break inside either part: base64 would skip it.
	dot := strings.IndexByte(c, '.')
	for _, text := range []string{c[:2] + "\r" + c[2:], c[:dot+3] + "\n" + c[dot+3:], c + "\n"} {
		if _, err := Verify(pub, text, "nABC", now); err != ErrMalformed {
			t.Fatalf("text with a line break %q: %v, want ErrMalformed", text, err)
		}
	}
	if _, err := Decode(c[:2] + "\r" + c[2:]); err != ErrMalformed {
		t.Fatalf("Decode of a payload with a line break: %v, want ErrMalformed", err)
	}
}
