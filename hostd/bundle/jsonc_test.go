package bundle

import (
	"bytes"
	"strings"
	"testing"
)

// TestUnmarshalJSONC: the JSONC wrangler and tailworks files allow is read
// (comments, trailing commas, CRLF, a comment at the end of the file with
// its newline), and the input is left as it was.
func TestUnmarshalJSONC(t *testing.T) {
	for _, doc := range []string{
		"{\n  // the worker\n  \"name\": \"w\", /* entry */ \"main\": \"index.js\",\n  \"triggers\": {\"crons\": [\"0 * * * *\",],},\n}\n",
		"{\"name\":\"w\",\"main\":\"index.js\"}\r\n// end\r\n",
		"{\"name\":\"w\",\"main\":\"index.js\"} /* end */",
		"{\"name\":\"w\",\"main\":\"index.js\"}\n// end\n",
		`{"name":"w","main":"index.js","vars":{"URL":"http://x/*/y","RE":"[{","Q":"\"//"}}`,
	} {
		in := []byte(doc)
		before := append([]byte(nil), in...)
		var v struct{ Name, Main string }
		if err := UnmarshalJSONC(in, &v); err != nil {
			t.Fatalf("UnmarshalJSONC(%q): %v", doc, err)
		}
		if v.Name != "w" || v.Main != "index.js" {
			t.Fatalf("UnmarshalJSONC(%q) = %+v", doc, v)
		}
		if !bytes.Equal(in, before) {
			t.Fatalf("UnmarshalJSONC(%q) modified its input: %q", doc, in)
		}
	}
}

// TestUnmarshalJSONCRefusals: what hostd's old stripper accepted and hujson
// refuses (#922: a leading comma, a // comment at the end of the file
// without a newline, the three inputs the differential found) is refused
// with the line and column, the EOF comment with a hint, and through Parse
// and the other readers the error names the file.
func TestUnmarshalJSONCRefusals(t *testing.T) {
	const hint = "(a // comment on the last line needs a newline after it)"
	for doc, want := range map[string]string{
		"[,]":                             "hujson: line 1, column 2: invalid character ',' at start of value",
		"{,}":                             "hujson: line 1, column 2: invalid character ',' at start of value",
		`{"a":1}//`:                       "hujson: line 1, column 8: parsing comment: unexpected EOF " + hint,
		"{\n  \"a\": 1\n}\n// no newline": "hujson: line 4, column 1: parsing comment: unexpected EOF " + hint,
		"/* unterminated":                 "hujson: line 1, column 1: parsing comment: unexpected EOF", // a newline wouldn't help: no hint
		`{"a":1,,}`:                       "hujson: line 1, column 8: invalid character ',' at start of value",
		`{"a":'x'}`:                       "hujson: line 1, column 6: invalid character '\\'' at start of value",
		`{"a":1} {"b":2}`:                 "hujson: line 1, column 9: invalid character '{' after top-level value",
		"":                                "hujson: line 1, column 1: parsing value: unexpected EOF",
	} {
		var v any
		err := UnmarshalJSONC([]byte(doc), &v)
		if err == nil || err.Error() != want {
			t.Errorf("UnmarshalJSONC(%q) = %v\n              want %s", doc, err, want)
		}
	}

	files := map[string][]byte{
		"wrangler.jsonc": []byte(`{"name":"w","main":"index.js"}//`),
		"index.js":       []byte("export default {}"),
	}
	_, err := Parse(files)
	if want := "bundle: wrangler.jsonc: hujson: line 1, column 31: parsing comment: unexpected EOF " + hint; err == nil || err.Error() != want {
		t.Errorf("Parse with an EOF comment in wrangler.jsonc = %v\n   want %s", err, want)
	}
	files["tailworks.jsonc"] = []byte("{\n  \"tier\": \"process\",\n}\n// end")
	_, err = Parse(files)
	if want := "bundle: tailworks.jsonc: hujson: line 4, column 1: parsing comment: unexpected EOF " + hint; err == nil || err.Error() != want {
		t.Errorf("Parse with an EOF comment in tailworks.jsonc = %v\n   want %s", err, want)
	}
	files["tailworks.jsonc"] = []byte(`{"runtime":"node","main":"server.js"}`)
	files["wrangler.jsonc"] = []byte(`{"queues":{"producers":[,]}}`)
	_, err = Parse(files)
	if want := "bundle: wrangler.jsonc: hujson: line 1, column 25: invalid character ',' at start of value"; err == nil || err.Error() != want {
		t.Errorf("Parse (node runtime) with a leading comma in wrangler.jsonc = %v\n   want %s", err, want)
	}
	_, err = D1Databases([]byte(`{,}`))
	if want := "wrangler.jsonc: hujson: line 1, column 2: invalid character ',' at start of value"; err == nil || err.Error() != want {
		t.Errorf("D1Databases with a leading comma = %v\n   want %s", err, want)
	}
}

// TestStandardJSONBounds: a document over MaxJSONC, or with more '[' and
// '{' than maxJSONCBrackets, is refused before hujson parses it (its
// recursion would be a fatal stack overflow at a million deep, and its
// syntax tree some 200 times the input), and a deep-but-sane one parses.
func TestStandardJSONBounds(t *testing.T) {
	deep := bytes.Repeat([]byte("["), maxJSONCBrackets+1)
	_, err := StandardJSON(deep)
	if want := "100001 '[' and '{' characters (at most 100000): nested too deeply for a config file"; err == nil || err.Error() != want {
		t.Errorf("StandardJSON(%d x '[') = %v, want %s", len(deep), err, want)
	}
	big := append(append([]byte(`{"a":"`), bytes.Repeat([]byte("x"), MaxJSONC)...), '"', '}')
	_, err = StandardJSON(big)
	if want := "1048584 bytes: a JSONC config file is at most 1024 KiB"; err == nil || err.Error() != want {
		t.Errorf("StandardJSON(%d bytes) = %v, want %s", len(big), err, want)
	}
	// Under both bounds: a thousand levels, and a string full of brackets
	// (they count, the bound is on bytes; a real config has few).
	ok := append(bytes.Repeat([]byte("["), 1000), bytes.Repeat([]byte("]"), 1000)...)
	var v any
	if err := UnmarshalJSONC(ok, &v); err != nil {
		t.Errorf("UnmarshalJSONC(1000 deep): %v", err)
	}
	var w struct{ A string }
	if err := UnmarshalJSONC(append(append([]byte(`{"a":"`), bytes.Repeat([]byte("[{"), 40_000)...), '"', '}'), &w); err != nil || !strings.HasPrefix(w.A, "[{[{") {
		t.Errorf("UnmarshalJSONC(80k brackets in a string) = %q, %v", w.A[:8], err)
	}
}
