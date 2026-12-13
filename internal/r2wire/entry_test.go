package r2wire

import (
	"errors"
	"testing"
)

// TestReadersAgree: Fold and Refs decode one struct, so each entry is
// readable for both or for neither, and ErrNewer for both or neither
// (#1000). Each of these was once refused by one reader only.
func TestReadersAgree(t *testing.T) {
	for _, tc := range []struct {
		line  string
		ok    bool
		newer bool
	}{
		{`{"o":"put","k":"a/1","row":{"size":"5"}}`, false, false},
		{`{"o":"put","k":"a/2","row":{"http":{"contentType":1}}}`, false, false},
		{`{"o":"part","id":"u1","n":"1","blob":"b1"}`, false, false},
		{`{"o":"compact","row":{"size":"x"}}`, false, false},
		{`{"o":"compact"}`, false, true},
		{`{"o":"put","k":"a/3","row":{"size":5,"blobs":[{"id":"b1"}]}}`, true, false},
		{`{"o":"part","id":"u1","n":1,"blob":"b1"}`, true, false},
	} {
		fold, refs := &Fold{}, &Refs{Want: map[string]bool{"b1": true}}
		for name, err := range map[string]error{"Fold": fold.Add([]byte(tc.line)), "Refs": refs.Add([]byte(tc.line))} {
			if (err == nil) != tc.ok {
				t.Errorf("%s.Add(%s) = %v, want ok %v", name, tc.line, err, tc.ok)
			}
			if errors.Is(err, ErrNewer) != tc.newer {
				t.Errorf("%s.Add(%s) = %v, want ErrNewer %v", name, tc.line, err, tc.newer)
			}
		}
	}
}
