package nodecert_test

// Fuzz harnesses for the node certificate (ADR-010, RFC §4.5–4.6): mgmt
// signs {tenant, object, stable node ID, tags, lim, …} with the tenant's
// OBO root key, and a receiving netd narrows a caller's capabilities to
// the lim of the certificate mgmt holds for the caller's node
// (THREAT-MODEL.md B3/B4). Oracles (negative security): the certificate
// verifies exactly inside its validity window, and any change to the
// signed payload or the signature, another key, another stable node ID or
// a clock outside the window is refused with the matching error; the wire
// text is canonical, so a string other than the one Sign produced never
// verifies; Decode never panics and reads the same payload Verify does.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/nodecert"
)

// miss reports an oracle miss. By default it only logs, so the seed run
// (`make test`) stays green while a finding is open; TW_FUZZ_STRICT=1
// makes it fatal (security/audit-2026-12/fuzzing.md §2.4).
func miss(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf(format, args...)
	}
	t.Logf("oracle miss: "+format, args...)
}

// Fixed keys, clock and payload, so a saved input reproduces byte for byte.
var (
	fuzzPriv  = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x42}, ed25519.SeedSize))
	fuzzPub   = fuzzPriv.Public().(ed25519.PublicKey)
	otherPriv = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x43}, ed25519.SeedSize))
	otherPub  = otherPriv.Public().(ed25519.PublicKey)
	fuzzNow   = time.Unix(1765000000, 0)
	fuzzNode  = "nABC"
	fuzzPay   = nodecert.Payload{V: 1, TenantID: "tn", ObjectID: "o1", StableNodeID: fuzzNode, Tags: []string{"tag:sub"},
		Lim: json.RawMessage(`{"x":{"tools":["a"]}}`), ParentID: "p1", RootID: "p1", IAT: fuzzNow.Unix(), EXP: fuzzNow.Add(nodecert.TTL).Unix()}
	fuzzCert = func() string {
		c, err := nodecert.Sign(fuzzPriv, fuzzPay)
		if err != nil {
			panic(err)
		}
		return c
	}()
)

var b64 = base64.RawURLEncoding

// split returns the decoded payload and signature of a well-formed cert.
func split(t *testing.T, cert string) (payload, sig []byte) {
	t.Helper()
	pb, sb, ok := strings.Cut(cert, ".")
	if !ok {
		t.Fatalf("cert %q has no separator", cert)
	}
	payload, err := b64.DecodeString(pb)
	if err != nil {
		t.Fatal(err)
	}
	sig, err = b64.DecodeString(sb)
	if err != nil {
		t.Fatal(err)
	}
	return payload, sig
}

// inWindow is the validity rule from the package doc: valid from 300 s
// before iat (clock skew) until exp, exclusive.
func inWindow(p nodecert.Payload, at time.Time) bool {
	return at.Unix() < p.EXP && at.Unix()+300 >= p.IAT
}

// FuzzVerifyMutated: the issued certificate verifies for its own node (and
// for an unnamed node) exactly while the clock is in its window, and is
// refused with ErrNodeID for any other node, ErrSignature under another
// key, ErrMalformed under a key of the wrong length (never a panic);
// flipping any byte of the signed payload or of the signature, or adding
// a byte to either, is refused; and flipping any byte of the wire text, or
// inserting one, is refused too, because a text that is not the canonical
// encoding of the payload and signature does not decode (canonical form).
//
// Fixed here: base64 accepted non-zero padding bits and ignored line
// breaks, so a certificate text with its last character changed, or with a
// CR inserted (the saved inputs), still decoded to the same bytes and
// verified: several wire strings for one certificate. Each field must now
// be the canonical encoding of its bytes; Sign's output is unchanged.
func FuzzVerifyMutated(f *testing.F) {
	for i := 0; i < len(fuzzCert); i += 5 {
		f.Add(i, byte(1), int64(0), fuzzNode)
	}
	f.Add(len(fuzzCert)-1, byte(1), int64(0), "")
	f.Add(0, byte(0), int64(-300), "nOTHER")
	f.Add(0, byte(0), int64(-301), fuzzNode)
	f.Add(0, byte(0), int64(nodecert.TTL/time.Second)-1, fuzzNode)
	f.Add(0, byte(0), int64(nodecert.TTL/time.Second), fuzzNode)
	f.Add(0, byte(0x80), int64(1<<40), fuzzNode)
	f.Fuzz(func(t *testing.T, idx int, x byte, skew int64, node string) {
		// Window and node checks on the untouched certificate.
		at := fuzzNow.Add(time.Duration(skew%(400*86400)) * time.Second)
		want := inWindow(fuzzPay, at)
		p, err := nodecert.Verify(fuzzPub, fuzzCert, fuzzNode, at)
		if (err == nil) != want {
			miss(t, "Verify at iat%+ds: %v, want accept %v", at.Unix()-fuzzPay.IAT, err, want)
		}
		if !want && err != nodecert.ErrExpired {
			miss(t, "Verify outside the window: %v, want ErrExpired", err)
		}
		if want && !samePayload(*p, fuzzPay) {
			miss(t, "Verify returned %+v, want %+v", *p, fuzzPay)
		}
		_, err = nodecert.Verify(fuzzPub, fuzzCert, node, fuzzNow)
		switch {
		case node == "" || node == fuzzNode:
			if err != nil {
				miss(t, "Verify for node %q: %v", node, err)
			}
		case err != nodecert.ErrNodeID:
			miss(t, "Verify for node %q: %v, want ErrNodeID", node, err)
		}
		if _, err := nodecert.Verify(otherPub, fuzzCert, fuzzNode, fuzzNow); err != nodecert.ErrSignature {
			miss(t, "Verify under another key: %v, want ErrSignature", err)
		}
		if klen := ((idx % 40) + 40) % 40; klen != ed25519.PublicKeySize {
			key := make(ed25519.PublicKey, klen)
			copy(key, fuzzPub)
			if _, err := nodecert.Verify(key, fuzzCert, fuzzNode, fuzzNow); err != nodecert.ErrMalformed {
				miss(t, "Verify under a %d-byte key: %v, want ErrMalformed", klen, err)
			}
		}

		if x == 0 {
			return
		}
		payload, sig := split(t, fuzzCert)
		// A changed or extended payload.
		mp := bytes.Clone(payload)
		i := ((idx % len(mp)) + len(mp)) % len(mp)
		mp[i] ^= x
		if _, err := nodecert.Verify(fuzzPub, b64.EncodeToString(mp)+"."+b64.EncodeToString(sig), fuzzNode, fuzzNow); err == nil {
			miss(t, "payload byte %d xor %#x still verifies: %s", i, x, mp)
		}
		if _, err := nodecert.Verify(fuzzPub, b64.EncodeToString(append(bytes.Clone(payload), x))+"."+b64.EncodeToString(sig), fuzzNode, fuzzNow); err == nil {
			miss(t, "a payload with a trailing byte %#x still verifies", x)
		}
		// A changed or extended signature.
		ms := bytes.Clone(sig)
		j := ((idx % len(ms)) + len(ms)) % len(ms)
		ms[j] ^= x
		if _, err := nodecert.Verify(fuzzPub, b64.EncodeToString(payload)+"."+b64.EncodeToString(ms), fuzzNode, fuzzNow); err != nodecert.ErrSignature {
			miss(t, "signature byte %d xor %#x: %v, want ErrSignature", j, x, err)
		}
		if _, err := nodecert.Verify(fuzzPub, b64.EncodeToString(payload)+"."+b64.EncodeToString(append(bytes.Clone(sig), x)), fuzzNode, fuzzNow); err != nodecert.ErrMalformed {
			miss(t, "a 65-byte signature: %v, want ErrMalformed", err)
		}
		// A changed wire text (canonical form).
		w := []byte(fuzzCert)
		k := ((idx % len(w)) + len(w)) % len(w)
		w[k] ^= x
		if _, err := nodecert.Verify(fuzzPub, string(w), fuzzNode, fuzzNow); err == nil {
			miss(t, "wire byte %d xor %#x (%q -> %q) still verifies: the text is not canonical", k, x, fuzzCert[k], w[k])
		}
		ins := fuzzCert[:k] + string(x) + fuzzCert[k:]
		if _, err := nodecert.Verify(fuzzPub, ins, fuzzNode, fuzzNow); err == nil {
			miss(t, "byte %#x inserted at wire offset %d still verifies: the text is not canonical", x, k)
		}
	})
}

// samePayload compares two payloads, lim by JSON value (Sign compacts it)
// and tags with nil and empty alike. Numbers in lim compare by their text,
// as caps decodes them (UseNumber): 1E700 is valid JSON that overflows a
// float64 (#1153).
func samePayload(a, b nodecert.Payload) bool {
	var la, lb any
	if len(a.Lim) > 0 && decodeLim(a.Lim, &la) != nil {
		return false
	}
	if len(b.Lim) > 0 && decodeLim(b.Lim, &lb) != nil {
		return false
	}
	ta, tb := a.Tags, b.Tags
	if len(ta) == 0 {
		ta = nil
	}
	if len(tb) == 0 {
		tb = nil
	}
	return a.V == b.V && a.TenantID == b.TenantID && a.ObjectID == b.ObjectID && a.StableNodeID == b.StableNodeID &&
		reflect.DeepEqual(ta, tb) && reflect.DeepEqual(la, lb) && a.ParentID == b.ParentID && a.RootID == b.RootID && a.IAT == b.IAT && a.EXP == b.EXP
}

func decodeLim(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

// FuzzSignVerify: for any payload, Sign fails exactly when lim is present
// and not JSON; a signed certificate decodes to the payload (V forced to
// 1; lim compacted) and verifies under its key exactly when it names an
// object and a node and the clock is in its window, refusing a nameless
// one as malformed and a clock outside as expired; another node is
// refused whatever else holds.
func FuzzSignVerify(f *testing.F) {
	now := fuzzNow.Unix()
	f.Add("tn", "o1", "nABC", "tag:sub,tag:x", `{"x":{"tools":["a"]}}`, "p1", "p1", now, now+86400)
	f.Add("tn", "o1", "nABC", "", "", "", "o1", now, now+1)
	f.Add("tn", "", "nABC", "", "", "", "", now, now+86400)
	f.Add("tn", "o1", "", "", "", "", "", now, now+86400)
	f.Add("tn", "o1", "nABC", "", `{"x":`, "", "", now, now+86400)
	f.Add("tn", "o1", "nABC", "", ` [1, 2] `, "", "", now, now+86400)
	f.Add("tn", "o1", "nABC", "", `null`, "", "", now+301, now+86400)
	f.Add("tn", "o1", "nABC", "", "", "", "", now+300, now)
	f.Add("t\xffn", "o ", "n<>&", "", `" <"`, "", "", now, now+86400)
	f.Fuzz(func(t *testing.T, tenant, object, node, tags, lim, parent, root string, iat, exp int64) {
		p := nodecert.Payload{TenantID: tenant, ObjectID: object, StableNodeID: node, ParentID: parent, RootID: root, IAT: iat, EXP: exp}
		if tags != "" {
			p.Tags = strings.Split(tags, ",")
		}
		if lim != "" {
			p.Lim = json.RawMessage(lim)
		}
		cert, err := nodecert.Sign(fuzzPriv, p)
		if wantErr := lim != "" && !json.Valid([]byte(lim)); (err != nil) != wantErr {
			miss(t, "Sign(%+v): %v, want error %v", p, err, wantErr)
		}
		if err != nil {
			return
		}
		p.V = 1
		d, err := nodecert.Decode(cert)
		if err != nil {
			miss(t, "Decode(Sign(%+v)) = %v", p, err)
			return
		}
		// JSON carries only UTF-8: a field holding invalid bytes comes back
		// with U+FFFD in their place (checked field by field: two invalid
		// neighbours can concatenate to valid UTF-8).
		clean := true
		for _, s := range []string{tenant, object, node, tags, lim, parent, root} {
			clean = clean && utf8.ValidString(s)
		}
		if clean && !samePayload(*d, p) {
			miss(t, "Decode(Sign(%+v)) = %+v", p, *d)
		}
		got, err := nodecert.Verify(fuzzPub, cert, "", fuzzNow)
		var want error
		switch {
		case object == "" || node == "":
			want = nodecert.ErrMalformed
		case !inWindow(p, fuzzNow):
			want = nodecert.ErrExpired
		}
		if !errors.Is(err, want) || (err == nil) != (want == nil) {
			miss(t, "Verify(Sign(%+v)) = %v, want %v", p, err, want)
		}
		if err == nil && !reflect.DeepEqual(got, d) {
			miss(t, "Verify and Decode disagree: %+v vs %+v", *got, *d)
		}
		if err == nil {
			if _, err := nodecert.Verify(fuzzPub, cert, node+"x", fuzzNow); err != nodecert.ErrNodeID {
				miss(t, "Verify for another node: %v", err)
			}
			if _, err := nodecert.Verify(otherPub, cert, node, fuzzNow); err != nodecert.ErrSignature {
				miss(t, "Verify under another key: %v", err)
			}
		}
	})
}

// FuzzDecode: Decode never panics; a string it accepts has a payload part
// that is the canonical encoding of what it decoded to; and no string but
// the issued certificate verifies under its key (forging is the only way,
// and the fuzzer has no key).
func FuzzDecode(f *testing.F) {
	payload, sig := split(&testing.T{}, fuzzCert)
	f.Add(fuzzCert)
	f.Add("")
	f.Add(".")
	f.Add("garbage")
	f.Add("a.b")
	f.Add(b64.EncodeToString(payload))
	f.Add(b64.EncodeToString(payload) + ".")
	f.Add(b64.EncodeToString([]byte("{}")) + "." + b64.EncodeToString(make([]byte, ed25519.SignatureSize)))
	f.Add(b64.EncodeToString([]byte("[]")) + "." + b64.EncodeToString(sig))
	f.Add(fuzzCert + "x")
	f.Add(fuzzCert[:len(fuzzCert)-1] + "B")
	f.Add(strings.ToUpper(fuzzCert))
	f.Fuzz(func(t *testing.T, cert string) {
		p, err := nodecert.Decode(cert)
		if err == nil {
			pb, _, _ := strings.Cut(cert, ".")
			raw, derr := b64.DecodeString(pb)
			if derr != nil {
				miss(t, "Decode accepted %q but its payload is not base64url: %v", cert, derr)
			} else if b64.EncodeToString(raw) != pb {
				miss(t, "Decode accepted a non-canonical payload encoding %q (canonical %q)", pb, b64.EncodeToString(raw))
			}
			if again, err := json.Marshal(p); err != nil {
				miss(t, "the decoded payload %+v does not re-marshal: %v", *p, err)
			} else if _, err := nodecert.Decode(b64.EncodeToString(again) + ".x"); err != nil {
				miss(t, "the re-marshalled payload %s does not decode: %v", again, err)
			}
		}
		_, verr := nodecert.Verify(fuzzPub, cert, "", fuzzNow)
		if verr == nil && cert != fuzzCert {
			miss(t, "a string other than the issued certificate verifies: %q", cert)
		}
		if verr == nil && err != nil {
			miss(t, "Verify accepts %q but Decode refuses it: %v", cert, err)
		}
	})
}
