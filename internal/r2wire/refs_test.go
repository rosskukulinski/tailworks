package r2wire

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func refsOf(t *testing.T, f *Refs, entries ...string) map[string]bool {
	t.Helper()
	for _, e := range entries {
		if err := f.Add([]byte(e)); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
	}
	return f.Referenced()
}

// TestRefsFixtures: in the JS-written fixtures, the multipart upload
// completes big.bin with blob b1 (the row names b1), its part b2 is
// dropped with the upload, and docs/hello.txt (also b1) is deleted.
func TestRefsFixtures(t *testing.T) {
	for _, n := range []string{"r2-index-v0.jsonl", "r2-index-v1.jsonl"} {
		fh, err := os.Open(filepath.Join("..", "..", "hostd", "gen", "testdata", "formats", n))
		if err != nil {
			t.Fatal(err)
		}
		f := &Refs{Want: map[string]bool{"b1": true, "b2": true, "b3": true}}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			if len(sc.Bytes()) == 0 {
				continue
			}
			if err := f.Add(sc.Bytes()); err != nil {
				t.Fatalf("%s: %v", n, err)
			}
		}
		fh.Close()
		if got := f.Referenced(); !reflect.DeepEqual(got, map[string]bool{"b1": true}) {
			t.Errorf("%s: %v, want b1", n, got)
		}
	}
}

func TestRefs(t *testing.T) {
	want := map[string]bool{"a": true, "b": true, "c": true, "p1": true, "p2": true, "q1": true}
	got := refsOf(t, &Refs{Want: want},
		`{"v":1,"o":"put","k":"k1","row":{"blobs":[{"id":"a"}]}}`,
		`{"v":1,"o":"put","k":"k1","row":{"blobs":[{"id":"b"}]}}`, // a superseded
		`{"v":1,"o":"put","k":"k2","row":{"blobs":[{"id":"c"},{"id":"zz"}]}}`,
		`{"v":1,"o":"put","k":"k3","row":{"blobs":[{"id":"zz"}]}}`,
		`{"v":1,"o":"del","k":"k2"}`, // c deleted
		`{"v":1,"o":"mpu","id":"u1","k":"m"}`,
		`{"v":1,"o":"part","id":"u1","n":1,"blob":"p1"}`,
		`{"v":1,"o":"part","id":"u1","n":2,"blob":"p2"}`,
		`{"v":1,"o":"part","id":"u1","n":2,"blob":"zz"}`, // p2 replaced
		`{"v":1,"o":"part","id":"u2","n":1,"blob":"q1"}`,
		`{"v":1,"o":"mpx","id":"u2"}`, // u2 aborted
	)
	if w := map[string]bool{"b": true, "p1": true}; !reflect.DeepEqual(got, w) {
		t.Fatalf("referenced %v, want %v", got, w)
	}
	// Completing u1 makes its row name p1; the upload's parts go.
	got = refsOf(t, &Refs{Want: want},
		`{"v":1,"o":"part","id":"u1","n":1,"blob":"p1"}`,
		`{"v":1,"o":"part","id":"u1","n":2,"blob":"p2"}`,
		`{"v":1,"o":"put","k":"m","row":{"blobs":[{"id":"p1"}]},"up":"u1"}`,
		`{"v":1,"o":"mpx","id":"u1"}`,
	)
	if w := map[string]bool{"p1": true}; !reflect.DeepEqual(got, w) {
		t.Fatalf("after complete: %v, want %v", got, w)
	}
}

func TestRefsNewer(t *testing.T) {
	for _, e := range []string{`{"v":2,"o":"put","k":"x","row":{}}`, `{"v":1,"o":"compact"}`} {
		if err := (&Refs{}).Add([]byte(e)); !errors.Is(err, ErrNewer) {
			t.Errorf("%s: %v", e, err)
		}
	}
}
