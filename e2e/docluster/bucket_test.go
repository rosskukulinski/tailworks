//go:build e2edocluster

package docluster

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
)

// TestBucketRequirements is issue #680 item 1: the fixture must do what
// workerd's cluster mode needs from a bucket before any other case means
// anything. Conditional PUT (If-None-Match: * creates only; If-Match:
// <ETag> replaces only that version), with exactly one winner when
// several writers race, ListObjectsV2 with continuation, GET and DELETE.
// workerd checks conditional writes again when it opens the bucket
// (server/cluster/cluster.rs), which every cluster case below exercises.
func TestBucketRequirements(t *testing.T) {
	rf := startRustFS(t)
	b := rf.bucket(t, "req")

	put := func(key, body string, hdr map[string]string) (int, string) {
		t.Helper()
		resp, rb, err := b.do("PUT", key, nil, []byte(body), hdr)
		if err != nil {
			t.Fatalf("PUT %s: %v", key, err)
		}
		if resp.StatusCode >= 300 {
			t.Logf("PUT %s %v: %s: %s", key, hdr, resp.Status, rb)
		}
		return resp.StatusCode, resp.Header.Get("ETag")
	}

	t.Run("IfNoneMatchCreatesOnce", func(t *testing.T) {
		if st, _ := put("own.json", "a", map[string]string{"If-None-Match": "*"}); st != 200 {
			t.Fatalf("first create: status %d, want 200", st)
		}
		if st, _ := put("own.json", "b", map[string]string{"If-None-Match": "*"}); st != 412 {
			t.Fatalf("second create over an existing key: status %d, want 412", st)
		}
		if got := get(t, b, "own.json"); got != "a" {
			t.Fatalf("after a refused create the object is %q, want %q", got, "a")
		}
	})

	t.Run("IfMatchReplacesOnlyThatVersion", func(t *testing.T) {
		st, e1 := put("lease.json", "v1", nil)
		if st != 200 || e1 == "" {
			t.Fatalf("plain PUT: status %d etag %q", st, e1)
		}
		st, e2 := put("lease.json", "v2", map[string]string{"If-Match": e1})
		if st != 200 || e2 == "" || e2 == e1 {
			t.Fatalf("If-Match current ETag: status %d etag %q (old %q), want 200 and a new ETag", st, e2, e1)
		}
		if st, _ := put("lease.json", "v3", map[string]string{"If-Match": e1}); st != 412 {
			t.Fatalf("If-Match stale ETag: status %d, want 412", st)
		}
		if got := get(t, b, "lease.json"); got != "v2" {
			t.Fatalf("after a refused replace the object is %q, want v2", got)
		}
		st, _ = put("missing.json", "x", map[string]string{"If-Match": e2})
		if st != 412 && st != 404 {
			t.Fatalf("If-Match on a missing key: status %d, want 412 or 404", st)
		}
		if resp, _, _ := b.do("HEAD", "missing.json", nil, nil, nil); resp.StatusCode != 404 {
			t.Fatalf("a refused If-Match created missing.json (HEAD %d)", resp.StatusCode)
		}
	})

	// Ownership claims are conditional creates that race: of N writers,
	// one may win.
	t.Run("RacingCreatesOneWinner", func(t *testing.T) {
		for round := 0; round < 5; round++ {
			key := fmt.Sprintf("race/%d", round)
			var mu sync.Mutex
			codes := map[int]int{}
			var wg sync.WaitGroup
			for i := 0; i < 16; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					resp, _, err := b.do("PUT", key, nil, []byte(fmt.Sprint(i)), map[string]string{"If-None-Match": "*"})
					mu.Lock()
					defer mu.Unlock()
					if err != nil {
						codes[-1]++
						return
					}
					codes[resp.StatusCode]++
				}(i)
			}
			wg.Wait()
			if codes[200] != 1 || codes[200]+codes[412] != 16 {
				t.Fatalf("round %d: 16 racing If-None-Match creates gave %v, want one 200 and fifteen 412", round, codes)
			}
		}
	})

	// The same race for replacements of one version (lease renewals and
	// takeovers both use If-Match).
	t.Run("RacingReplacesOneWinner", func(t *testing.T) {
		_, etag := put("epoch.json", "0", nil)
		var mu sync.Mutex
		codes := map[int]int{}
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				resp, _, err := b.do("PUT", "epoch.json", nil, []byte(fmt.Sprint(i+1)), map[string]string{"If-Match": etag})
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					codes[-1]++
					return
				}
				codes[resp.StatusCode]++
			}(i)
		}
		wg.Wait()
		if codes[200] != 1 || codes[200]+codes[412] != 16 {
			t.Fatalf("16 racing If-Match replaces gave %v, want one 200 and fifteen 412", codes)
		}
	})

	t.Run("ListObjectsV2", func(t *testing.T) {
		for i := 0; i < 25; i++ {
			put(fmt.Sprintf("do/ns/obj/log/1/%04d", i), "f", nil)
		}
		put("do/other/x", "f", nil)
		keys, pages, err := b.list("do/ns/", 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 25 || pages != 3 {
			t.Fatalf("ListObjectsV2 prefix do/ns/ max-keys 10: %d keys in %d pages, want 25 in 3", len(keys), pages)
		}
		for i := 1; i < len(keys); i++ {
			if keys[i-1] >= keys[i] {
				t.Fatalf("keys not in order: %q then %q", keys[i-1], keys[i])
			}
		}
	})

	t.Run("Delete", func(t *testing.T) {
		resp, _, err := b.do("DELETE", "own.json", nil, nil, nil)
		if err != nil || resp.StatusCode != 204 && resp.StatusCode != 200 {
			t.Fatalf("DELETE: %v %v", resp, err)
		}
		if resp, _, _ := b.do("GET", "own.json", nil, nil, nil); resp.StatusCode != 404 {
			t.Fatalf("GET after DELETE: %d, want 404", resp.StatusCode)
		}
		// A create after the delete succeeds again.
		if st, _ := put("own.json", "c", map[string]string{"If-None-Match": "*"}); st != 200 {
			t.Fatalf("create after delete: %d", st)
		}
	})
}

func get(t *testing.T, b *s3c, key string) string {
	t.Helper()
	resp, body, err := b.do("GET", key, nil, nil, nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET %s: %v %v", key, resp, err)
	}
	return string(body)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// artifactDir is e2e/docluster/results/<test>/ (gitignored): logs and
// workerd configs that outlive the test.
func artifactDir(t *testing.T) string {
	d := filepath.Join("results", unsafeName.ReplaceAllString(t.Name(), "_"))
	os.MkdirAll(d, 0o755)
	return d
}

// TestBucketCheck runs hostd's own bucket check (hostd/dobucket/check.go,
// the one tw up --do-bucket, tw doctor and tw-hostd run) against the
// fixture: a server the suite shows to be fit must pass it.
func TestBucketCheck(t *testing.T) {
	rf := startRustFS(t)
	b := rf.bucket(t, "check")
	f := dobucket.Flags{Bucket: "s3://" + b.bucket + "/tw", Endpoint: b.endpoint, Region: "us-east-1", TimeDivisor: 1}
	cfg, err := f.Open(func(k string) string {
		return map[string]string{"AWS_ACCESS_KEY_ID": b.key, "AWS_SECRET_ACCESS_KEY": b.sec}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Check(context.Background()); err != nil {
		t.Fatalf("hostd's bucket check refused %s: %v", rf.where(), err)
	}
	keys, _, err := b.list("tw/", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Fatalf("the check left keys behind: %v", keys)
	}
}
