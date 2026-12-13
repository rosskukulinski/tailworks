package r2wire

import (
	"errors"
	"testing"
)

// TestReadersAgree: Fold and Refs decode an entry the same way, so they
// accept and refuse the same entries and agree on ErrNewer (issue #1000;
// the first four cases are the saved inputs under testdata/fuzz/FuzzAdd).
func TestReadersAgree(t *testing.T) {
	const (
		ok = iota
		bad
		newer
	)
	for _, tc := range []struct {
		in   string
		want int
	}{
		{`{"o":"put","k":"a/1","row":{"size":"5"}}`, bad},
		{`{"o":"put","k":"a/2","row":{"http":{"contentType":1}}}`, bad},
		{`{"o":"part","id":"u1","n":"1","blob":"b1"}`, bad},
		{`{"o":"compact","row":{"size":"x"}}`, newer},
		{`{"v":2,"o":"put","k":"x","row":{"size":"x"}}`, newer},
		{`{"v":2,"o":"put","k":"x","row":{}}`, newer},
		{`{"v":1,"o":"compact"}`, newer},
		{`{"v":"2","o":"compact"}`, bad},
		{`{"v":1.5,"o":"del","k":"x"}`, bad},
		{`{"o":1,"row":{"size":"x"}}`, bad},
		{`{"o":"put","k":1}`, bad},
		{`{"o":"put","k":"a","row":{"blobs":[{"id":2}]}}`, bad},
		{`{"o":"put","k":"a","up":3}`, bad},
		{`not json`, bad},
		{``, bad},
		{`[]`, bad},
		{`{"o":"put","k":"a","row":{"size":1,"http":{"contentType":"text/plain"},"blobs":[{"id":"b1"}]},"up":"u1"}`, ok},
		{`{"v":1,"o":"part","id":"u1","n":1,"blob":"b1"}`, ok},
		{`{"o":"mpu","id":"u1","k":"a"}`, ok},
		{`{"o":"mpx","id":"u1"}`, ok},
		{`{"v":null,"o":"del","k":"x"}`, ok},
	} {
		for name, add := range map[string]func([]byte) error{
			"Fold": (&Fold{}).Add,
			"Refs": (&Refs{Want: map[string]bool{"b1": true}}).Add,
		} {
			err := add([]byte(tc.in))
			got := ok
			if errors.Is(err, ErrNewer) {
				got = newer
			} else if err != nil {
				got = bad
			}
			if got != tc.want {
				t.Errorf("%s.Add(%s) = %v, want %v", name, tc.in, err, []string{"accepted", "an error", "ErrNewer"}[tc.want])
			}
		}
	}
}
