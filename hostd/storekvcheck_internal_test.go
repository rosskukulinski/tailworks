package hostd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/kvwire"
)

// TestStoreAppendRefusesUnreadableKV (issue #998): the host API refuses a
// kv append whose entry KV cannot read back (a key or metadata KV's rules
// refuse, or not a kvwire entry at all) with 400 bad_request naming the
// entry, before anything reaches mgmt. A batch of kvwire entries is
// forwarded whole, and so are the raw bytes of another kind (r2).
func TestStoreAppendRefusesUnreadableKV(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []map[string]any // the appends mgmt saw, with the request path
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		json.NewDecoder(r.Body).Decode(&body)
		body["path"] = r.URL.Path
		mu.Lock()
		seen = append(seen, body)
		mu.Unlock()
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(201)
		w.Write([]byte(`{"incarnation":"si_1","head":1}`))
	}))
	t.Cleanup(mg.Close)
	h := &Host{mgmt: &mgmtapi.Client{Base: mg.URL, HTTP: mg.Client()}, workloads: map[string]*workload{}}
	w := &workload{h: h, tenantID: "tn", name: "app", epoch: 3}
	h.workloads["tn/app"] = w
	inst := &instance{h: h, w: w, app: &bundle.App{Stores: []bundle.StoreBinding{
		{Kind: "kv", Binding: "KV", Name: "sessions"},
		{Kind: "r2", Binding: "FILES", Name: "files"},
	}}}
	appendTo := func(kind, name string, entries ...map[string]any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"kind": kind, "name": name, "after": 0, "entries": entries})
		rec := httptest.NewRecorder()
		h.hostAPI(inst).ServeHTTP(rec, httptest.NewRequest("POST", "http://hostd/v1/store/append", bytes.NewReader(b)))
		var m map[string]any
		json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	entry := func(ckey string, data []byte) map[string]any { return map[string]any{"ckey": ckey, "data": data} }
	good := kvwire.Encode(kvwire.Header{Key: "a", Metadata: `{"m":1}`}, []byte("1"))

	for _, bad := range []struct {
		data []byte
		want string
	}{
		{kvwire.Encode(kvwire.Header{Key: ""}, []byte("unnameable")), "entries[1]: kvwire: key: key names must not be empty"},
		{[]byte("\x01\x00\x00\x00\x02{}"), "entries[1]: kvwire: key: key names must not be empty"},
		{kvwire.Encode(kvwire.Header{Key: ".."}, nil), `entries[1]: kvwire: key: illegal key name ".."`},
		{kvwire.Encode(kvwire.Header{Key: strings.Repeat("k", kvwire.MaxKeyBytes+1)}, nil), "entries[1]: kvwire: key: UTF-8 encoded length of 513 exceeds key length limit of 512"},
		{kvwire.Encode(kvwire.Header{Key: "b", Metadata: "{"}, []byte("2")), "entries[1]: kvwire: metadata: metadata must be JSON"},
		{[]byte{1, 0, 0}, "entries[1]: kvwire: not a v1 KV entry"},
	} {
		code, m := appendTo("kv", "sessions", entry("a", good), entry("x", bad.data))
		if code != 400 || m["code"] != "bad_request" || m["message"] != bad.want {
			t.Fatalf("append of %x: %d %v, want 400 bad_request %q", bad.data, code, m, bad.want)
		}
	}
	mu.Lock()
	n := len(seen)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("mgmt saw %d appends of refused batches", n)
	}

	// kvwire entries go through whole; r2 bytes are not looked at.
	del := kvwire.Encode(kvwire.Header{Key: "gone", Delete: true}, nil)
	if code, m := appendTo("kv", "sessions", entry("a", good), entry("gone", del)); code != 200 || m["head"] != float64(1) {
		t.Fatalf("kvwire append: %d %v", code, m)
	}
	if code, m := appendTo("r2", "files", entry("", []byte("hello"))); code != 200 {
		t.Fatalf("r2 append: %d %v", code, m)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || !strings.HasSuffix(seen[0]["path"].(string), "/stores/kv/sessions/journal") || !strings.HasSuffix(seen[1]["path"].(string), "/stores/r2/files/journal") {
		t.Fatalf("mgmt saw %v", seen)
	}
	data := func(req map[string]any, i int) string {
		return req["entries"].([]any)[i].(map[string]any)["data"].(string)
	}
	if es := seen[0]["entries"].([]any); len(es) != 2 || data(seen[0], 0) != base64.StdEncoding.EncodeToString(good) || data(seen[0], 1) != base64.StdEncoding.EncodeToString(del) {
		t.Fatalf("kv entries as mgmt saw them: %v", seen[0])
	}
	if data(seen[1], 0) != base64.StdEncoding.EncodeToString([]byte("hello")) {
		t.Fatalf("r2 entry as mgmt saw it: %v", seen[1])
	}
}
