package v1

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// TestValidBase64CharsMatchesRegexp: the fast `format: byte` check accepts
// exactly what kin-openapi's regexp does.
func TestValidBase64CharsMatchesRegexp(t *testing.T) {
	re := regexp.MustCompile(openapi3.FormatOfStringByte)
	check := func(s string) {
		t.Helper()
		if got, want := validBase64Chars(s) == nil, re.MatchString(s); got != want {
			t.Fatalf("%q: fast=%v regexp=%v", s, got, want)
		}
	}
	for _, s := range []string{"", "=", "==", "U3dhZ2dlciByb2Nrcw==", "a-_+/9Z", "ab=c", "ab==\n", "\nab", "a b", "é", "ab=", "=a", "a\x00"} {
		check(s)
	}
	alphabet := "aZ09+/-_=\n .é\x00"
	rng := rand.New(rand.NewSource(1))
	for range 20000 {
		b := make([]byte, rng.Intn(8))
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		check(string(b))
	}
}

// TestValidatorByteFormat: `format: byte` runs the fast check process-wide
// (byteformat.go's init), with and without the 2020-12 validator and its
// cache, and a value outside the alphabet is still refused.
func TestValidatorByteFormat(t *testing.T) {
	// The process-wide validator is the fast one: kin-openapi's regexp
	// took seconds on a value this size (the bound is the behaviour under
	// test; the one-pass check takes microseconds).
	big := strings.Repeat("QUJD", 1<<18) // 1 MiB of valid base64
	start := time.Now()
	if err := openapi3.SchemaStringFormats["byte"].Validate(big); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("format byte on 1 MiB took %v: byteformat.go's init did not replace kin-openapi's regexp", d)
	}
	if err := openapi3.SchemaStringFormats["byte"].Validate("not base64!"); err == nil {
		t.Fatal("a non-base64 string passed format: byte")
	}
	s := &openapi3.Schema{Type: &openapi3.Types{"string"}, Format: "byte"}
	var cache openapi3.JSONSchema2020Cache
	for _, opts := range [][]openapi3.SchemaValidationOption{
		nil,
		{openapi3.EnableJSONSchema2020(), openapi3.WithJSONSchema2020Cache(&cache)},
		{openapi3.EnableJSONSchema2020(), openapi3.WithJSONSchema2020Cache(&cache)}, // the cached validator
	} {
		if err := s.VisitJSON("U3dhZ2dlciByb2Nrcw==", opts...); err != nil {
			t.Fatal(err)
		}
		if err := s.VisitJSON("not base64!", opts...); err == nil {
			t.Fatal("a non-base64 string passed format: byte")
		}
	}
}
