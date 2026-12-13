package mgmt

import (
	"context"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// TestKVListCountsUnreadable (issue #998): a kv journal entry whose key or
// metadata KV's rules refuse does not take the namespace down. The
// listing still has every good key and says how many such entries it left
// out (`unreadable`, the whole namespace's count on every page), and
// get/put/delete of the good keys work. Only a writer bypassing the KV
// module could append such an entry, and the journal API refuses it from
// a host and from an admin with 400 naming its index, as it refuses an
// entry that is not a kvwire entry at all (#1046); the test writes them
// straight to the store, as entries that got in before the gates.
func TestKVListCountsUnreadable(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	c, h1 := s.e.c, s.e.asHost("h1")
	base := "/v1/tenants/" + s.tenant + "/workloads/support/stores/kv/sessions"
	val := func(k string) string { return base + "/value?key=" + k }
	ctx := context.Background()

	c.ok("PUT", base, nil, nil)
	c.ok("PUT", val("a"), map[string]any{"value": []byte("1")}, nil)
	c.ok("PUT", val("b"), map[string]any{"value": []byte("2"), "metadata": map[string]any{"m": 1}}, nil)

	// Refused at the journal API, host and admin alike: nothing appended.
	var st StoreInfo
	c.ok("GET", base, nil, &st)
	raw := func(ckey string, data []byte) map[string]any { return map[string]any{"ckey": ckey, "data": data} }
	for _, bad := range []struct {
		data []byte
		want string
	}{
		{kvwire.Encode(kvwire.Header{Key: ""}, []byte("unnameable")), "entries[1]: kvwire: key: key names must not be empty"},
		{[]byte("\x01\x00\x00\x00\x02{}"), "entries[1]: kvwire: key: key names must not be empty"},
		{kvwire.Encode(kvwire.Header{Key: ".."}, nil), `entries[1]: kvwire: key: illegal key name ".."`},
		{kvwire.Encode(kvwire.Header{Key: strings.Repeat("k", kvwire.MaxKeyBytes+1)}, nil), "entries[1]: kvwire: key: UTF-8 encoded length of 513 exceeds key length limit of 512"},
		{kvwire.Encode(kvwire.Header{Key: "c", Metadata: "{"}, []byte("3")), "entries[1]: kvwire: metadata: metadata must be JSON"},
	} {
		batch := []any{entry("ok", "fine"), raw("x", bad.data)}
		for _, who := range []struct {
			c     *apiClient
			epoch int64
		}{{h1, s.epoch}, {c, 0}} {
			body := who.c.fail("POST", s.journal(who.epoch, ""), map[string]any{"after": st.Head, "incarnation": st.Incarnation, "entries": batch}, 400, "bad_request")
			if msg, _ := body["message"].(string); msg != bad.want {
				t.Fatalf("message %q, want %q", msg, bad.want)
			}
		}
	}
	var after StoreInfo
	if c.ok("GET", base, nil, &after); after.Head != st.Head {
		t.Fatalf("a refused batch appended: head %d, was %d", after.Head, st.Head)
	}

	// Three entries that got in anyway, sealed as mgmt seals them: an
	// unnameable put, a put of "a" with bad metadata, a delete of "b" with
	// bad metadata.
	m := s.e.m
	sj, err := m.storeJournal()
	if err != nil {
		t.Fatal(err)
	}
	key, err := m.storeKey(ctx, s.tenant, st.Incarnation)
	if err != nil {
		t.Fatal(err)
	}
	seal := func(seq int64, data []byte) ([]byte, error) { return sealStoreEntry(key, st.Incarnation, seq, data) }
	in := []storeEntryIn{
		{CKey: storeCKey(key, "x"), Data: kvwire.Encode(kvwire.Header{Key: ""}, []byte("unnameable"))},
		{CKey: storeCKey(key, "y"), Data: kvwire.Encode(kvwire.Header{Key: "a", Metadata: "{"}, []byte("9"))},
		{CKey: storeCKey(key, "z"), Data: kvwire.Encode(kvwire.Header{Key: "b", Delete: true, Metadata: `"` + strings.Repeat("m", kvwire.MaxMetadataBytes) + `"`}, nil)},
	}
	if _, err := sj.AppendStore(ctx, s.tenant, "support", kvwire.Kind, "sessions", st.Incarnation, st.Head, in, seal, StoreMaxBytes, 0, m.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}

	// The good keys are listed with the count; the bad put of "a" and the
	// bad delete of "b" were not applied; the good keys still read.
	var page KVKeyPage
	c.ok("GET", base+"/keys", nil, &page)
	if len(page.Keys) != 2 || page.Keys[0].Name != "a" || page.Keys[1].Name != "b" || page.Unreadable != 3 || !page.ListComplete {
		t.Fatalf("list: %+v", page)
	}
	c.ok("GET", base+"/keys?prefix=b", nil, &page)
	if len(page.Keys) != 1 || page.Unreadable != 3 {
		t.Fatalf("list under a prefix counts the whole namespace: %+v", page)
	}
	var v KVValue
	if c.ok("GET", val("a"), nil, &v); string(v.Value) != "1" {
		t.Fatalf("get a: %+v", v)
	}
	if c.ok("GET", val("b"), nil, &v); string(v.Value) != "2" || string(v.Metadata) != `{"m":1}` {
		t.Fatalf("get b: %+v %s", v, v.Metadata)
	}
	// The good keys stay writable; the count stays (nothing compacts the
	// bad entries away).
	c.okStatus("DELETE", val("a"), nil, nil)
	c.ok("PUT", val("c"), map[string]any{"value": []byte("3")}, nil)
	c.ok("GET", base+"/keys", nil, &page)
	if len(page.Keys) != 2 || page.Keys[0].Name != "b" || page.Keys[1].Name != "c" || page.Unreadable != 3 {
		t.Fatalf("list after writes: %+v", page)
	}
	c.fail("GET", val("a"), nil, 404, "not_found")
}
