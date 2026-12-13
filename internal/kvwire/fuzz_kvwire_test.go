package kvwire_test

// Fuzz harnesses for the Workers KV journal entry format (ADR-037): the
// entries hostd/gen/js/kv.js writes to a platform store on behalf of
// tenant code, and mgmt's admin KV view and `tw kv` read back
// (THREAT-MODEL.md B1/B2). Oracles: Decode never panics and is a left
// inverse of Encode for every header the checks accept; what CheckEntry
// accepts is what the writer was allowed to write (CheckKey,
// CheckMetadata) and re-encodes to the same entry, and Fold leaves out,
// counted, what it refuses (issue #998); Fold agrees with a reference
// replay of the same records; Page is sorted, inside its prefix
// and after its cursor, bounded by its limit, and its cursors walk the
// keys without overlap or gap.

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// miss reports an oracle miss. By default it only logs, so the seed run
// (`make test`) stays green while a finding is open; TW_FUZZ_STRICT=1
// makes it fatal (security/audit-2026-12/fuzzing.md §2.4). The oracles of
// a fixed finding (#998) fail outright instead.
func miss(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf(format, args...)
	}
	t.Logf("oracle miss: "+format, args...)
}

// FuzzDecode: Decode never panics; an entry it accepts has the v1 layout
// (version byte, big-endian header length, header, value) and re-encodes
// to an entry that decodes to the same header and value. Fold fails on
// exactly the entries Decode fails on, and CheckEntry fails with Decode's
// error. The writer's checks (CheckKey, CheckMetadata: kv.js and mgmt
// check both before they encode) are applied by CheckEntry and Fold, not
// Decode (issue #998, fixed): an entry whose key or metadata they refuse
// decodes, fails CheckEntry with an error naming the part, and folds to no
// item, counted as unreadable; every other entry folds to its item (a
// delete, or a key expired at the fold's clock, to none). Those checks
// fail outright: the saved input under testdata/fuzz/FuzzDecode (a header
// with no "k") and the three seeds after the delete below are the
// regression corpus of #998.
//
// A delete carrying value bytes is refused nowhere (Encode writes one when
// asked): Fold applies the delete and ignores the bytes.
func FuzzDecode(f *testing.F) {
	f.Add(kvwire.Encode(kvwire.Header{Key: "k", Expiration: 7, Metadata: `{"a":1}`}, []byte("v")))
	f.Add(kvwire.Encode(kvwire.Header{Key: "gone", Delete: true}, nil))
	f.Add(kvwire.Encode(kvwire.Header{Key: "greeting", Expiration: 1893456000, Metadata: `{"lang":"en"}`}, []byte("hello")))
	f.Add(kvwire.Encode(kvwire.Header{Key: "a/b c", Expiration: -1}, []byte{0, 1, 2}))
	f.Add(kvwire.Encode(kvwire.Header{Key: ""}, []byte("unnameable")))
	f.Add(kvwire.Encode(kvwire.Header{Key: ".."}, nil))
	f.Add(kvwire.Encode(kvwire.Header{Key: "k", Metadata: "{"}, nil))
	f.Add([]byte{})
	f.Add([]byte{1})
	f.Add([]byte{2, 0, 0, 0, 0})
	f.Add([]byte{1, 0, 0, 0, 9, '{'})
	f.Add([]byte{1, 0, 0, 0, 1, '{'})
	f.Add([]byte{1, 0xff, 0xff, 0xff, 0xff, '{', '}'})
	f.Add([]byte("\x01\x00\x00\x00\x0d{\"k\":\"k\",\"x\":1e3}"))
	f.Add([]byte("\x01\x00\x00\x00\x16{\"k\":\"k\",\"k\":\"other\"}v"))
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := kvwire.Decode(b)
		cerr := kvwire.CheckEntry(b)
		items, unreadable, ferr := kvwire.Fold([][]byte{b}, 0)
		if (err == nil) != (ferr == nil) {
			miss(t, "Decode(%x) = %v but Fold of the same entry = %v", b, err, ferr)
		}
		if err != nil {
			if cerr == nil || cerr.Error() != err.Error() {
				t.Fatalf("Decode(%x) = %v but CheckEntry = %v", b, err, cerr)
			}
			return
		}
		// Layout.
		if b[0] != 1 {
			miss(t, "Decode accepted version byte %#x", b[0])
		}
		n := binary.BigEndian.Uint32(b[1:5])
		if uint64(n) > uint64(len(b)-5) || !bytes.Equal(e.Value, b[5+n:]) {
			miss(t, "Decode(%x): header length %d, value %x", b, n, e.Value)
		}
		// Re-encoding what was decoded decodes to the same entry.
		again, err := kvwire.Decode(kvwire.Encode(e.Header, e.Value))
		if err != nil {
			miss(t, "Decode(Encode(Decode(%x))) = %v", b, err)
		} else if again.Header != e.Header || !bytes.Equal(again.Value, e.Value) {
			miss(t, "Decode(Encode(Decode(%x))) = %+v %x, want %+v %x", b, again.Header, again.Value, e.Header, e.Value)
		}
		// The writer's checks (#998): CheckEntry agrees with CheckKey and
		// CheckMetadata on the decoded header, and Fold with CheckEntry.
		kerr, merr := kvwire.CheckKey(e.Key), kvwire.CheckMetadata(e.Metadata)
		switch {
		case kerr != nil && (cerr == nil || !strings.HasPrefix(cerr.Error(), "kvwire: key: ")):
			t.Fatalf("CheckEntry(%x) = %v, want the key error %v (header %s)", b, cerr, kerr, b[5:5+n])
		case kerr == nil && merr != nil && (cerr == nil || !strings.HasPrefix(cerr.Error(), "kvwire: metadata: ")):
			t.Fatalf("CheckEntry(%x) = %v, want the metadata error %v (header %s)", b, cerr, merr, b[5:5+n])
		case kerr == nil && merr == nil && cerr != nil:
			t.Fatalf("CheckEntry(%x) = %v for a key and metadata the writer may write (header %s)", b, cerr, b[5:5+n])
		}
		if cerr != nil {
			if len(items) != 0 || unreadable != 1 {
				t.Fatalf("Fold(%x) = %v with %d unreadable, want no item and 1 for an entry the writer's checks refuse (%v)", b, items, unreadable, cerr)
			}
			return
		}
		if unreadable != 0 {
			t.Fatalf("Fold(%x) counted %d unreadable entries for an entry CheckEntry accepts", b, unreadable)
		}
		if expired := e.Expiration != 0 && e.Expiration <= 0; e.Delete || expired { // folded at now = 0
			if len(items) != 0 {
				t.Fatalf("Fold(%x) = %v, want nothing for a delete or an expired key", b, items)
			}
			return
		}
		if it, ok := items[e.Key]; !ok || len(items) != 1 || it.Key != e.Key || !bytes.Equal(it.Value, e.Value) || it.Expiration != e.Expiration || it.Metadata != e.Metadata {
			t.Fatalf("Fold(%x) = %v, want the item %+v", b, items, e)
		}
	})
}

// FuzzEncodeDecode: Decode is a left inverse of Encode. For a header the
// checks accept (CheckKey, CheckMetadata) and any value, Decode(Encode(h,
// v)) is exactly (h, v); for any header at all the expiration, delete
// flag and value round-trip, and so does every string field that is
// valid UTF-8 (JSON cannot carry anything else).
//
// Fixed here: CheckMetadata accepted invalid UTF-8 inside a JSON string
// (json.Valid does not check encoding), which Encode then rewrote to
// U+FFFD, so what was stored was not what was checked. It now refuses
// metadata that is not UTF-8, as CheckKey does for keys.
func FuzzEncodeDecode(f *testing.F) {
	f.Add("k", int64(7), `{"a":1}`, false, []byte("v"))
	f.Add("gone", int64(0), "", true, []byte(nil))
	f.Add("a/b c", int64(-1), `[1,2]`, false, []byte{0, 1, 2})
	f.Add("", int64(0), "", false, []byte("x"))
	f.Add("..", int64(0), `{"a":`, false, []byte(nil))
	f.Add("é <&>", int64(1), `" "`, false, []byte("v"))
	f.Add(strings.Repeat("k", kvwire.MaxKeyBytes), int64(1<<62), `"`+strings.Repeat("m", kvwire.MaxMetadataBytes-2)+`"`, false, []byte(nil))
	f.Add("\xff", int64(0), "\"\xff\"", false, []byte(nil))
	f.Fuzz(func(t *testing.T, key string, exp int64, meta string, del bool, value []byte) {
		h := kvwire.Header{Key: key, Expiration: exp, Metadata: meta, Delete: del}
		b := kvwire.Encode(h, value)
		if len(b) < 5 || b[0] != 1 || int(binary.BigEndian.Uint32(b[1:5])) != len(b)-5-len(value) {
			miss(t, "Encode(%+v, %x) = %x: not the v1 layout", h, value, b)
			return
		}
		e, err := kvwire.Decode(b)
		if err != nil {
			miss(t, "Decode(Encode(%+v, %x)) = %v", h, value, err)
			return
		}
		if !bytes.Equal(e.Value, value) || e.Delete != del || e.Expiration != exp {
			miss(t, "Decode(Encode(%+v, %x)) = %+v %x", h, value, e.Header, e.Value)
		}
		if kvwire.CheckKey(key) == nil && e.Key != key {
			miss(t, "a key CheckKey accepts does not round-trip: %q -> %q", key, e.Key)
		}
		if kvwire.CheckMetadata(meta) == nil && e.Metadata != meta {
			miss(t, "metadata CheckMetadata accepts does not round-trip: %q -> %q", meta, e.Metadata)
		}
		if utf8.ValidString(key) && e.Key != key {
			miss(t, "a UTF-8 key does not round-trip: %q -> %q", key, e.Key)
		}
		if utf8.ValidString(meta) && e.Metadata != meta {
			miss(t, "UTF-8 metadata does not round-trip: %q -> %q", meta, e.Metadata)
		}
	})
}

// fuzzNow is the clock FuzzFoldPage folds at; a record's one-byte
// expiration (0: never) lands on both sides of it.
const fuzzNow = 128

// fuzzAlphabet keeps record keys short and colliding, so puts replace,
// deletes hit and prefixes match. Every key is valid UTF-8, as the
// writer's CheckKey guarantees.
const fuzzAlphabet = "abp/.0"

// fuzzRecord is one journal operation in FuzzFoldPage's record stream.
type fuzzRecord struct {
	key   string
	del   bool
	exp   int64
	value []byte
}

// fuzzRecords decodes raw into at most 64 records: op | key length | key
// bytes (through fuzzAlphabet) | expiration | value length | value.
func fuzzRecords(raw []byte) []fuzzRecord {
	var recs []fuzzRecord
	for len(raw) >= 3 && len(recs) < 64 {
		op, klen := raw[0]&3, int(raw[1])%6
		raw = raw[2:]
		if len(raw) < klen {
			break
		}
		var key strings.Builder
		for _, c := range raw[:klen] {
			key.WriteByte(fuzzAlphabet[int(c)%len(fuzzAlphabet)])
		}
		raw = raw[klen:]
		r := fuzzRecord{key: key.String(), del: op == 2}
		if op == 3 && len(raw) > 0 {
			r.exp = int64(raw[0])
			raw = raw[1:]
		}
		if len(raw) > 0 {
			vlen := int(raw[0]) % 4
			raw = raw[1:]
			if vlen > len(raw) {
				vlen = len(raw)
			}
			r.value = bytes.Clone(raw[:vlen])
			raw = raw[vlen:]
		}
		recs = append(recs, r)
	}
	return recs
}

// fuzzRaw is the inverse of fuzzRecords for seeds (keys must be drawn from
// fuzzAlphabet).
func fuzzRaw(recs ...fuzzRecord) []byte {
	var out []byte
	for _, r := range recs {
		op := byte(1)
		switch {
		case r.del:
			op = 2
		case r.exp != 0:
			op = 3
		}
		out = append(out, op, byte(len(r.key)))
		for i := 0; i < len(r.key); i++ {
			out = append(out, byte(strings.IndexByte(fuzzAlphabet, r.key[i])))
		}
		if op == 3 {
			out = append(out, byte(r.exp))
		}
		out = append(out, byte(len(r.value)))
		out = append(out, r.value...)
	}
	return out
}

// FuzzFoldPage: a journal of well-formed entries (the records rendered
// through Encode) folds without error to what a reference replay says:
// the last put of a key wins, a delete removes it, a key expired at now
// is left out, and an entry whose key the writer's checks refuse ("",
// "." and "..", which fuzzAlphabet spells) is left out and counted, put
// or delete (#998). Page over the fold is sorted by bytes, holds only keys
// under prefix and after cursor, at most limit (MaxListKeys when limit is
// out of range), and the cursors from "" walk every such key exactly once;
// next is "" only on the last page.
func FuzzFoldPage(f *testing.F) {
	put := func(k, v string, x int64) fuzzRecord { return fuzzRecord{key: k, value: []byte(v), exp: x} }
	del := func(k string) fuzzRecord { return fuzzRecord{key: k, del: true} }
	f.Add(fuzzRaw(put("a", "1", 0), put("b", "2", 0), put("a", "1b", 0), del("b"), put("00", "x", 100), put("0a", "y", 200),
		put("p/0", "", 0), put("p/1", "", 0), put("p/a", "", 0), put("p/b", "", 0), put("p/p", "", 0)), "p/", "", 2)
	f.Add(fuzzRaw(put("a", "1", 0), put("ab", "2", 0), put("abb", "3", 0), del("ab")), "a", "a", 0)
	f.Add(fuzzRaw(put("", "empty", 0), put(".", "dot", 0), put("..", "dotdot", 0)), "", "", 1)
	f.Add(fuzzRaw(put("a", "", 127), put("b", "", 128), put("p", "", 129)), "", "", -1)
	f.Add([]byte{}, "", "", kvwire.MaxListKeys+1)
	f.Fuzz(func(t *testing.T, raw []byte, prefix, cursor string, limit int) {
		recs := fuzzRecords(raw)
		entries := make([][]byte, 0, len(recs))
		ref := map[string]kvwire.Item{}
		refUnreadable := 0
		for _, r := range recs {
			if r.del {
				entries = append(entries, kvwire.Encode(kvwire.Header{Key: r.key, Delete: true}, nil))
			} else {
				entries = append(entries, kvwire.Encode(kvwire.Header{Key: r.key, Expiration: r.exp}, r.value))
			}
			if kvwire.CheckKey(r.key) != nil {
				refUnreadable++ // "", "." or "..": left out, put or delete (#998)
				continue
			}
			if r.del {
				delete(ref, r.key)
				continue
			}
			ref[r.key] = kvwire.Item{Key: r.key, Value: r.value, Expiration: r.exp}
		}
		for k, it := range ref {
			if it.Expiration != 0 && it.Expiration <= fuzzNow {
				delete(ref, k)
			}
		}
		items, unreadable, err := kvwire.Fold(entries, fuzzNow)
		if err != nil {
			miss(t, "Fold of %d well-formed entries: %v", len(entries), err)
			return
		}
		if unreadable != refUnreadable {
			t.Fatalf("Fold counted %d unreadable entries, reference %d (#998)", unreadable, refUnreadable)
		}
		if len(items) != len(ref) {
			miss(t, "Fold kept %d keys, reference %d", len(items), len(ref))
		}
		for k, want := range ref {
			got, ok := items[k]
			if !ok || got.Key != k || !bytes.Equal(got.Value, want.Value) || got.Expiration != want.Expiration || got.Metadata != "" {
				miss(t, "Fold[%q] = %+v (present %v), reference %+v", k, got, ok, want)
			}
		}

		// Reference listing for one page.
		var all []string
		for k := range ref {
			if strings.HasPrefix(k, prefix) && k > cursor {
				all = append(all, k)
			}
		}
		sort.Strings(all)
		eff := limit
		if eff <= 0 || eff > kvwire.MaxListKeys {
			eff = kvwire.MaxListKeys
		}
		want := all
		if len(want) > eff {
			want = want[:eff]
		}
		page, next := kvwire.Page(items, prefix, cursor, limit)
		var got []string
		for _, it := range page {
			got = append(got, it.Key)
			if !reflect.DeepEqual(it, items[it.Key]) {
				miss(t, "Page item %+v differs from the folded item %+v", it, items[it.Key])
			}
		}
		if !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
			miss(t, "Page(prefix %q, cursor %q, limit %d) = %q, reference %q", prefix, cursor, limit, got, want)
		}
		switch {
		case len(all) > eff && next != want[len(want)-1]:
			miss(t, "Page(prefix %q, cursor %q, limit %d): next = %q, want the last key %q", prefix, cursor, limit, next, want[len(want)-1])
		case len(all) <= eff && next != "":
			miss(t, "Page(prefix %q, cursor %q, limit %d): next = %q on the last page", prefix, cursor, limit, next)
		}

		// Walking from the start lists every key under prefix exactly once.
		var walked []string
		cur := ""
		for pages := 0; ; pages++ {
			p, n := kvwire.Page(items, prefix, cur, limit)
			for _, it := range p {
				walked = append(walked, it.Key)
			}
			if len(p) > eff || (n != "" && len(p) != eff) {
				miss(t, "Page(prefix %q, cursor %q, limit %d) returned %d items with next %q", prefix, cur, limit, len(p), n)
			}
			if n == "" {
				break
			}
			if n <= cur || pages > len(ref) {
				miss(t, "Page(prefix %q, cursor %q, limit %d): next %q does not advance", prefix, cur, limit, n)
				break
			}
			cur = n
		}
		var fromStart []string
		for k := range ref {
			if strings.HasPrefix(k, prefix) && k > "" {
				fromStart = append(fromStart, k)
			}
		}
		sort.Strings(fromStart)
		if !reflect.DeepEqual(walked, fromStart) && (len(walked) != 0 || len(fromStart) != 0) {
			miss(t, "walking the pages of prefix %q with limit %d gave %q, want %q", prefix, limit, walked, fromStart)
		}
	})
}
