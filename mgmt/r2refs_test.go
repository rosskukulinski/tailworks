package mgmt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestR2ReferencedBlobs: POST …/stores/r2/{name}/referenced answers which
// of the blob IDs a host asks about the bucket's index names (live rows
// and parts of unfinished uploads), to any host, lease or not; a bucket
// with no store names nothing; an index from a newer
// tailworks are refused, so the sweep deletes nothing.
func TestR2ReferencedBlobs(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	h1, h2 := s.e.asHost("h1"), s.e.asHost("h2")
	base := "/v1/tenants/" + s.tenant + "/workloads/support/stores/r2/photos"
	id := func(c byte) string { return strings.Repeat(string(c), 32) }
	var got struct {
		Referenced []string `json:"referenced"`
	}
	ask := func(ids ...string) []string {
		t.Helper()
		got.Referenced = nil
		h2.ok("POST", base+"/referenced", map[string]any{"ids": ids}, &got)
		return got.Referenced
	}
	if r := ask(id('a')); r == nil || len(r) != 0 {
		t.Fatalf("no store: %v, want []", r)
	}

	row := func(blobs ...string) map[string]any {
		bs := []any{}
		for _, b := range blobs {
			bs = append(bs, map[string]any{"id": b, "size": 1})
		}
		return map[string]any{"version": "v1", "size": 1, "etag": "e", "uploaded": 7, "checksums": map[string]any{}, "http": map[string]any{}, "custom": map[string]any{}, "blobs": bs}
	}
	ent := func(ckey string, e map[string]any) map[string]any {
		b, _ := json.Marshal(e)
		return map[string]any{"ckey": ckey, "data": b}
	}
	journal := fmt.Sprintf("%s/journal?epoch=%d", base, s.epoch)
	var r StoreAppendResult
	h1.ok("POST", journal, map[string]any{"after": 0, "entries": []any{
		ent("o:k1", map[string]any{"v": 1, "o": "put", "k": "k1", "row": row(id('a'))}),
		ent("o:k1", map[string]any{"v": 1, "o": "put", "k": "k1", "row": row(id('b'))}),
		ent("o:k2", map[string]any{"v": 1, "o": "put", "k": "k2", "row": row(id('c'))}),
		ent("o:k2", map[string]any{"v": 1, "o": "del", "k": "k2"}),
		ent("u:u1", map[string]any{"v": 1, "o": "mpu", "id": "u1", "k": "m", "http": map[string]any{}, "custom": map[string]any{}, "created": 1}),
		ent("p:u1:1", map[string]any{"v": 1, "o": "part", "id": "u1", "n": 1, "blob": id('d'), "size": 5, "etag": "e", "md5": "m"}),
	}}, &r)
	if r := ask(id('a'), id('b'), id('c'), id('d'), id('e'), id('b')); strings.Join(r, ",") != id('b')+","+id('d') {
		t.Fatalf("referenced: %v, want b and d", r)
	}

	h1.ok("POST", journal, map[string]any{"after": r.Head, "incarnation": r.Incarnation, "entries": []any{
		ent("o:z", map[string]any{"v": 2, "o": "put", "k": "z", "row": row()}),
	}}, nil)
	h2.fail("POST", base+"/referenced", map[string]any{"ids": []string{id('b')}}, 409, "version_skew")
}
