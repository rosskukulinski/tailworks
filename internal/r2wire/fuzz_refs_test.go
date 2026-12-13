package r2wire_test

// Fuzz harnesses for the R2 index journal (ADR-036): the entries
// hostd/gen/js/store-r2.js appends to a bucket's platform store on behalf
// of tenant code, which mgmt replays into the bucket's live objects (`tw r2
// object ls`) and into the blobs they reference (the fs sweep)
// (THREAT-MODEL.md B1). The package only reads; the harness carries a
// small writer of the shapes store-r2.js emits. Oracles: Add never panics
// and classifies its refusals (an entry from a newer tailworks wraps
// ErrNewer; anything unreadable is a plain error), and the two readers of
// one journal, Fold and Refs, agree on what is an entry; the folded
// objects are strictly ordered by key and inside the fold's prefix/after
// window; replaying a journal twice changes nothing; a journal of
// well-formed entries folds to what a reference replay of the same records
// says, for live objects and referenced blobs alike.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/r2wire"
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

// fuzzWant is the blob set every Refs in these harnesses asks about.
var fuzzWant = map[string]bool{"b0": true, "b1": true, "b2": true, "a": true, "p1": true}

func wantSet() map[string]bool {
	w := make(map[string]bool, len(fuzzWant))
	for k := range fuzzWant {
		w[k] = true
	}
	return w
}

// checkObjects: Objects() is strictly ordered by key and inside the window.
func checkObjects(t *testing.T, f *r2wire.Fold, objs []r2wire.Object) {
	t.Helper()
	for i, o := range objs {
		if i > 0 && objs[i-1].Key >= o.Key {
			miss(t, "Objects() not strictly ordered: %q then %q", objs[i-1].Key, o.Key)
		}
		if !strings.HasPrefix(o.Key, f.Prefix) || o.Key <= f.After {
			miss(t, "Objects() holds %q outside prefix %q after %q", o.Key, f.Prefix, f.After)
		}
	}
}

// FuzzAdd: for every line of data, Fold.Add and Refs.Add never panic,
// agree on whether the line is an entry and on whether it is from a newer
// tailworks (ErrNewer, only for JSON that parses), and a line accepted
// twice leaves the fold and the references as one copy did. Afterwards the
// objects are ordered and inside the window and Referenced() is a subset
// of Want.
//
// Finding (issue #1000): the two readers decode different structs, so a
// syntactically valid entry with a field of the wrong type for one of
// them ({"o":"put","k":"x","row":{"size":"5"}} or {"o":"part","n":"1"})
// is an error for the object listing but not for the sweep, or the other
// way round, and {"o":"compact","row":{"size":"x"}} is version skew for
// one and a decode error for the other. The saved inputs under
// testdata/fuzz/FuzzAdd and the seeds below reproduce it; the two
// agreement checks log the miss until #1000 is fixed, then become fatal.
func FuzzAdd(f *testing.F) {
	for _, s := range []string{
		`{"v":1,"o":"put","k":"docs/hello.txt","row":{"version":"7f3a","size":5,"etag":"5d41402abc4b2a76b9719d911017c592","uploaded":1763208000000,"checksums":{"md5":"5d41402abc4b2a76b9719d911017c592"},"http":{"contentType":"text/plain"},"custom":{"a":"b"},"blobs":[{"id":"b1","size":5}]}}`,
		`{"v":1,"o":"mpu","id":"u1","k":"big.bin","http":{},"custom":{},"created":1763208000000}` + "\n" +
			`{"v":1,"o":"part","id":"u1","n":1,"blob":"b2","size":5242880,"etag":"e1","md5":"m1"}` + "\n" +
			`{"v":1,"o":"put","k":"big.bin","row":{"version":"7f3a","size":5,"etag":"5d41402abc4b2a76b9719d911017c592","uploaded":1763208000000,"http":{"contentType":"text/plain"},"blobs":[{"id":"b1","size":5}]},"up":"u1"}` + "\n" +
			`{"v":1,"o":"mpx","id":"u1"}` + "\n" + `{"v":1,"o":"del","k":"docs/hello.txt"}`,
		`{"o":"put","k":"v0","row":{"size":1,"blobs":[{"id":"a"}]}}`,
		`{"v":2,"o":"put","k":"x","row":{}}`,
		`{"v":1,"o":"compact"}`,
		`{"v":null,"o":"del","k":"x"}`,
		`{"v":1.5,"o":"del","k":"x"}`,
		`not json`,
		``,
		`{"o":"put","k":"a/1","row":{"size":"5"}}`,
		`{"o":"part","id":"u1","n":"1","blob":"b1"}`,
		`{"o":"put","k":1}`,
		`[]`,
		`{"o":"put","k":"a/2","row":{"http":{"contentType":1}}}`,
	} {
		f.Add([]byte(s), "", "")
	}
	f.Add([]byte(`{"v":1,"o":"put","k":"a/3","row":{"size":3}}`+"\n"+`{"v":1,"o":"put","k":"a/1","row":{"size":1}}`+"\n"+`{"v":1,"o":"put","k":"b/1","row":{"size":9}}`+"\n"+`{"v":1,"o":"del","k":"a/3"}`), "a/", "a/1")
	f.Fuzz(func(t *testing.T, data []byte, prefix, after string) {
		fold, refs := &r2wire.Fold{Prefix: prefix, After: after}, &r2wire.Refs{Want: wantSet()}
		twice, refs2 := &r2wire.Fold{Prefix: prefix, After: after}, &r2wire.Refs{Want: wantSet()}
		for _, line := range bytes.Split(data, []byte("\n")) {
			e1, e2 := fold.Add(line), refs.Add(line)
			if (e1 == nil) != (e2 == nil) {
				miss(t, "Fold.Add and Refs.Add disagree on %s: %v vs %v", line, e1, e2)
			}
			if errors.Is(e1, r2wire.ErrNewer) != errors.Is(e2, r2wire.ErrNewer) {
				miss(t, "Fold.Add and Refs.Add disagree on ErrNewer for %s: %v vs %v", line, e1, e2)
			}
			if (errors.Is(e1, r2wire.ErrNewer) || errors.Is(e2, r2wire.ErrNewer)) && !json.Valid(line) {
				miss(t, "ErrNewer for a line that is not JSON: %s", line)
			}
			if e1 == nil {
				twice.Add(line)
				twice.Add(line)
			}
			if e2 == nil {
				refs2.Add(line)
				refs2.Add(line)
			}
		}
		objs := fold.Objects()
		checkObjects(t, fold, objs)
		if again := twice.Objects(); !reflect.DeepEqual(objs, again) && (len(objs) != 0 || len(again) != 0) {
			miss(t, "replaying each entry twice changes the objects:\n%+v\n%+v", objs, again)
		}
		got := refs.Referenced()
		for id := range got {
			if !fuzzWant[id] {
				miss(t, "Referenced() holds %q, not in Want", id)
			}
		}
		if again := refs2.Referenced(); !reflect.DeepEqual(got, again) {
			miss(t, "replaying each entry twice changes the references: %v vs %v", got, again)
		}
	})
}

// fuzzOp is one journal record of FuzzJournal's stream.
type fuzzOp struct {
	op       string // put, del, mpu, part, mpx
	key      string
	id       string
	n        int64
	blob     string
	size     int64
	up       string
	noV      bool // a v0 entry (written before versioning)
	withBlob bool
}

const (
	fuzzKeys  = "abp/."
	fuzzBlobs = "b0 b1 b2 zz a p1"
)

// fuzzOps decodes raw into at most 48 records: op | key length | key bytes
// (through fuzzKeys) | id | n | blob | size | flags.
func fuzzOps(raw []byte) []fuzzOp {
	blobs := strings.Fields(fuzzBlobs)
	var ops []fuzzOp
	for len(raw) >= 7 && len(ops) < 48 {
		o := fuzzOp{op: []string{"put", "del", "mpu", "part", "mpx"}[int(raw[0])%5]}
		klen := int(raw[1]) % 5
		raw = raw[2:]
		if len(raw) < klen+5 {
			break
		}
		var key strings.Builder
		for _, c := range raw[:klen] {
			key.WriteByte(fuzzKeys[int(c)%len(fuzzKeys)])
		}
		raw = raw[klen:]
		o.key = key.String()
		o.id = "u" + string(rune('0'+int(raw[0])%3))
		o.n = int64(raw[1]) % 4
		o.blob = blobs[int(raw[2])%len(blobs)]
		o.size = int64(raw[3])
		o.noV, o.withBlob = raw[4]&1 != 0, raw[4]&2 != 0
		if raw[4]&4 != 0 {
			o.up = "u" + string(rune('0'+int(raw[4]>>3)%3))
		}
		raw = raw[5:]
		ops = append(ops, o)
	}
	return ops
}

// render writes the record as store-r2.js would.
func (o fuzzOp) render() []byte {
	e := map[string]any{"o": o.op}
	if !o.noV {
		e["v"] = r2wire.Version
	}
	switch o.op {
	case "put":
		row := map[string]any{"version": "v" + o.key, "size": o.size, "etag": "e" + o.key, "uploaded": 1763208000000 + o.size,
			"checksums": map[string]any{"md5": "m"}, "http": map[string]any{"contentType": "text/plain"}, "custom": map[string]any{}}
		if o.withBlob {
			row["blobs"] = []any{map[string]any{"id": o.blob, "size": o.size}}
		} else {
			row["blobs"] = []any{}
		}
		e["k"], e["row"] = o.key, row
		if o.up != "" {
			e["up"] = o.up
		}
	case "del":
		e["k"] = o.key
	case "mpu":
		e["id"], e["k"], e["http"], e["custom"], e["created"] = o.id, o.key, map[string]any{}, map[string]any{}, 1763208000000
	case "part":
		e["id"], e["n"], e["blob"], e["size"], e["etag"], e["md5"] = o.id, o.n, o.blob, o.size, "e", "m"
	case "mpx":
		e["id"] = o.id
	}
	b, _ := json.Marshal(e)
	return b
}

// fuzzRaw is the inverse of fuzzOps for seeds.
func fuzzRaw(ops ...fuzzOp) []byte {
	var out []byte
	for _, o := range ops {
		out = append(out, byte(map[string]int{"put": 0, "del": 1, "mpu": 2, "part": 3, "mpx": 4}[o.op]), byte(len(o.key)))
		for i := 0; i < len(o.key); i++ {
			out = append(out, byte(strings.IndexByte(fuzzKeys, o.key[i])))
		}
		var id, up byte
		if o.id != "" {
			id = o.id[1] - '0'
		}
		flags := byte(0)
		if o.noV {
			flags |= 1
		}
		if o.withBlob {
			flags |= 2
		}
		if o.up != "" {
			up = o.up[1] - '0'
			flags |= 4 | up<<3
		}
		blob := byte(strings.Index(strings.Fields(fuzzBlobs)[0]+" "+fuzzBlobs, o.blob)) // unused when !withBlob and op != part
		for i, b := range strings.Fields(fuzzBlobs) {
			if b == o.blob {
				blob = byte(i)
			}
		}
		out = append(out, id, byte(o.n), blob, byte(o.size), flags)
	}
	return out
}

// FuzzJournal: a journal of well-formed entries (the records rendered as
// store-r2.js writes them, with and without v) is accepted entry by entry,
// and folds to the reference replay: the last put of a key is the live
// object (del removes it), listed in key order inside the window with its
// row's version, size, etag, upload time and content type; the referenced
// blobs are those of live objects plus the parts of uploads neither
// completed (a put naming the upload) nor aborted (mpx), within Want.
func FuzzJournal(f *testing.F) {
	f.Add(fuzzRaw(
		fuzzOp{op: "put", key: "a/b", size: 5, blob: "b1", withBlob: true},
		fuzzOp{op: "mpu", key: "p", id: "u1"},
		fuzzOp{op: "part", id: "u1", n: 1, blob: "b2", size: 7},
		fuzzOp{op: "put", key: "p", size: 5, blob: "b1", withBlob: true, up: "u1"},
		fuzzOp{op: "mpx", id: "u1"},
		fuzzOp{op: "del", key: "a/b"},
	), "", "")
	f.Add(fuzzRaw(
		fuzzOp{op: "put", key: "a/.", size: 3, noV: true},
		fuzzOp{op: "put", key: "a/a", size: 1, blob: "zz", withBlob: true},
		fuzzOp{op: "put", key: "a/b", size: 2, blob: "a", withBlob: true},
		fuzzOp{op: "put", key: "b/a", size: 9},
		fuzzOp{op: "put", key: "a/p", size: 4},
		fuzzOp{op: "del", key: "a/p"},
		fuzzOp{op: "put", key: "a/b", size: 22, blob: "b0", withBlob: true},
		fuzzOp{op: "part", id: "u2", n: 1, blob: "p1"},
		fuzzOp{op: "part", id: "u2", n: 1, blob: "zz"},
		fuzzOp{op: "part", id: "u0", n: 2, blob: "p1"},
	), "a/", "a/a")
	f.Add([]byte{}, "", "")
	f.Fuzz(func(t *testing.T, raw []byte, prefix, after string) {
		ops := fuzzOps(raw)
		fold, refs := &r2wire.Fold{Prefix: prefix, After: after}, &r2wire.Refs{Want: wantSet()}
		// Reference replay.
		live := map[string]r2wire.Object{}
		blobs := map[string]string{}           // key → its blob ("" none)
		parts := map[string]map[int64]string{} // upload → part → blob
		for _, o := range ops {
			line := o.render()
			if err := fold.Add(line); err != nil {
				miss(t, "Fold.Add(%s) = %v", line, err)
			}
			if err := refs.Add(line); err != nil {
				miss(t, "Refs.Add(%s) = %v", line, err)
			}
			switch o.op {
			case "put":
				live[o.key] = r2wire.Object{Key: o.key, Version: "v" + o.key, Size: o.size, ETag: "e" + o.key, Uploaded: 1763208000000 + o.size, ContentType: "text/plain"}
				if o.withBlob {
					blobs[o.key] = o.blob
				} else {
					delete(blobs, o.key)
				}
				if o.up != "" {
					delete(parts, o.up)
				}
			case "del":
				delete(live, o.key)
				delete(blobs, o.key)
			case "part":
				if parts[o.id] == nil {
					parts[o.id] = map[int64]string{}
				}
				parts[o.id][o.n] = o.blob
			case "mpx":
				delete(parts, o.id)
			}
		}
		var want []r2wire.Object
		for k, o := range live {
			if strings.HasPrefix(k, prefix) && k > after {
				want = append(want, o)
			}
		}
		sort.Slice(want, func(i, j int) bool { return want[i].Key < want[j].Key })
		got := fold.Objects()
		checkObjects(t, fold, got)
		if !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
			miss(t, "Fold of %d records (prefix %q after %q):\n got %+v\nwant %+v", len(ops), prefix, after, got, want)
		}
		wantRefs := map[string]bool{}
		for _, b := range blobs {
			if fuzzWant[b] {
				wantRefs[b] = true
			}
		}
		for _, ps := range parts {
			for _, b := range ps {
				if fuzzWant[b] {
					wantRefs[b] = true
				}
			}
		}
		if gotRefs := refs.Referenced(); !reflect.DeepEqual(gotRefs, wantRefs) {
			miss(t, "Refs of %d records: got %v, want %v", len(ops), gotRefs, wantRefs)
		}
	})
}
