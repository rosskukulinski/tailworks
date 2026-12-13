package mgmt

import (
	"errors"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// TestStoreKVJournalRefusesNonKVWire (#1046): an append to a kv store whose
// entry is not a kvwire entry is refused as a whole with 400 bad_request
// naming the first bad entry, so no read of the namespace can fail on it
// later; kvwire entries still append and read back, and other kinds still
// take opaque bytes.
func TestStoreKVJournalRefusesNonKVWire(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	c, h1 := s.e.c, s.e.asHost("h1")
	val := "/v1/tenants/" + s.tenant + "/workloads/support/stores/kv/sessions/value?key="
	raw := func(ckey, data string) map[string]any { return map[string]any{"ckey": ckey, "data": []byte(data)} }
	wantMsg := func(body map[string]any, want string) {
		t.Helper()
		if msg, _ := body["message"].(string); !strings.HasPrefix(msg, want) || !strings.Contains(msg, "kvwire:") {
			t.Fatalf("message %q, want it to start %q and name the kvwire error", msg, want)
		}
	}

	// The fuzzer's write (#1042): "hello", not a kvwire entry.
	wantMsg(h1.fail("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{raw("a", "hello")}}, 400, "bad_request"), "entries[0]: ")
	c.fail("GET", val+"a", nil, 404, "unknown_store") // refused before the store was created

	var r StoreAppendResult
	if st := h1.okStatus("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("a", "one")}}, &r); st != 201 || r.Head != 1 {
		t.Fatalf("kvwire append: %d %+v", st, r)
	}
	var v KVValue
	if c.ok("GET", val+"a", nil, &v); string(v.Value) != "one" {
		t.Fatalf("read back: %+v", v)
	}

	// A bad entry at index 2 refuses the whole batch: nothing is appended.
	batch := []any{entry("b", "two"), entry("c", "three"), raw("d", "\x01\x00"), raw("e", "x")}
	wantMsg(h1.fail("POST", s.journal(s.epoch, ""), map[string]any{"after": r.Head, "incarnation": r.Incarnation, "entries": batch}, 400, "bad_request"), "entries[2]: ")
	// An admin append is checked the same way.
	wantMsg(c.fail("POST", s.journal(0, ""), map[string]any{"after": r.Head, "incarnation": r.Incarnation, "entries": batch}, 400, "bad_request"), "entries[2]: ")
	var st StoreInfo
	if c.ok("GET", "/v1/tenants/"+s.tenant+"/workloads/support/stores/kv/sessions", nil, &st); st.Head != 1 || st.Entries != 1 {
		t.Fatalf("after the refused batch: %+v", st)
	}
	c.fail("GET", val+"b", nil, 404, "not_found")
	if c.ok("GET", val+"a", nil, &v); string(v.Value) != "one" {
		t.Fatalf("read after the refused batch: %+v", v)
	}

	// A rebuilt journal (rejournal-host) is checked too.
	h1.ok("POST", s.storePath("kv", "sessions", "retire", s.epoch), map[string]any{"after": r.Head, "incarnation": r.Incarnation}, nil)
	host := s.storePath("kv", "sessions", "rejournal-host", s.epoch)
	var b StoreRejournalResult
	h1.ok("POST", host, map[string]any{"phase": "begin"}, &b)
	wantMsg(h1.fail("POST", host, map[string]any{"phase": "append", "incarnation": b.Incarnation, "entries": []any{raw("a", "hello")}}, 400, "bad_request"), "entries[0]: ")
	h1.ok("POST", host, map[string]any{"phase": "append", "incarnation": b.Incarnation, "entries": []any{entry("a", "one")}}, nil)

	// Other kinds are opaque to mgmt: raw bytes still append.
	h1.ok("POST", s.storePath("r2", "files", "journal", s.epoch), map[string]any{"after": 0, "entries": []any{raw("", "hello")}}, nil)
}

// TestCheckStoreEntries: only kv entries are decoded.
func TestCheckStoreEntries(t *testing.T) {
	ok := []StoreEntryIn{{Data: kvwire.Encode(kvwire.Header{Key: "k"}, []byte("v"))}}
	bad := []StoreEntryIn{ok[0], {Data: []byte("hello")}}
	if err := checkStoreEntries(kvwire.Kind, ok); err != nil {
		t.Fatalf("kvwire entry: %v", err)
	}
	err := checkStoreEntries(kvwire.Kind, bad)
	var e *Error
	if !errors.As(err, &e) || e.Status != 400 || e.Code != "bad_request" || !strings.HasPrefix(e.Message, "entries[1]: kvwire: ") {
		t.Fatalf("bad entry: %v", err)
	}
	for _, kind := range []string{"r2", storeKindD1, "probe"} {
		if err := checkStoreEntries(kind, bad); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}
