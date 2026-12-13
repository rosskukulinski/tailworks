package gen

// Fuzz harnesses for the workerd config hostd writes for tenant code
// (security/audit-2026-12/fuzzing.md, ws-fuzzing; issue #941; boundary B1
// of THREAT-MODEL.md). config.capnp is Cap'n Proto text built by string
// concatenation (gen.go and the per-feature files), and every
// tenant-chosen string in it (var names and values, class and binding
// names, module paths, secrets) goes through cq. TestCapnpConfigNotInjectable
// pins the known cases; these harnesses check the general property with a
// differential oracle: an independent tokenizer for capnp text literals,
// written here from the grammar workerd's config loader uses, must read
// back exactly the string cq was given, and a whole generated config must
// keep the token skeleton of one generated from safe names (one string
// literal per field, no new fields). TestCapnpQuoteWorkerd
// (capnp_workerd_test.go) runs the pinned workerd on the same seeds, so the
// tokenizer is known to agree with the real parser.
//
// The grammar. capnp's lexer (c++/src/capnp/compiler/lexer.c++ in the
// capnproto repository) lexes a string literal with
// kj::parse::doubleQuotedString (c++/src/kj/parse/char.h): a '"', then any
// number of characters that are not '\', newline or '"', or escape
// sequences, then a '"'. An escape sequence is a '\' followed by one of
//
//	a b f n r t v    the C control characters BEL BS FF LF CR TAB VT
//	' " \ ?          themselves
//	xHH              exactly two hex digits, one byte
//	o, oo or ooo     one to three octal digits, one byte
//
// Comments run from '#' to the end of the line. capnproto.org/language.html
// adds only that Text is UTF-8 and NUL-terminated. So a raw newline or an
// unescaped '"' ends a literal early, and a raw '\' starts an escape: those
// are the bytes the quoting must never let through, and what capnpUnquote
// reports.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// CapnpQuoteSeeds are the strings both FuzzCapnpQuote and
// TestCapnpQuoteWorkerd start from: the delimiters and escapes of the
// grammar above, the capnp syntax a value could try to close and reopen,
// control bytes, DEL, non-ASCII UTF-8 (two to four bytes), the Unicode
// line separators and BOM, and invalid UTF-8.
var CapnpQuoteSeeds = []string{
	"",
	"plain",
	`say "hi"`,
	`back\slash and \" and \\`,
	"line1\nline2\r\n\ttabbed",
	capnpEvil,
	"\x00\x01\x1f\x7f",
	"\x1b[31mred\x1b[0m",
	"\\x41\\n\\101\\0",
	"\x01a", // cq writes \x01 then a: the grammar takes exactly two hex digits
	"\x001", // \x00 then an octal-looking digit
	"#comment",
	"embed \"x\"",
	"'single'",
	"?",
	"héllo wörld ✓ 日本語 😀",
	"\u2028\u2029\ufeff",
	"\xff\xfe",
	"\xc0\xaf",
	"\xed\xa0\x80",
}

// capnpEvil is TestCapnpConfigNotInjectable's value: it closes the
// literal, adds a binding and reopens a literal if the quoting lets it.
const capnpEvil = "x\"),\n    (name = \"EVIL\", service = \"hostd\"),\n    (name = \"Y\", text = \""

// capnpUnquote reads one double-quoted capnp text literal at the start of
// s (the grammar in the file comment). It returns the decoded string and
// the number of bytes of s the literal took, so a caller can tell a
// literal that ends early from one that ends at the end of s.
func capnpUnquote(s string) (string, int, error) {
	if s == "" || s[0] != '"' {
		return "", 0, errors.New("not a string literal")
	}
	var b strings.Builder
	i := 1
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"':
			return b.String(), i + 1, nil
		case c == '\n':
			return "", i, errors.New("raw newline inside the literal")
		case c != '\\':
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			return "", i, errors.New("backslash at the end of the input")
		}
		e := s[i+1]
		switch {
		case e == 'a':
			b.WriteByte('\a')
		case e == 'b':
			b.WriteByte('\b')
		case e == 'f':
			b.WriteByte('\f')
		case e == 'n':
			b.WriteByte('\n')
		case e == 'r':
			b.WriteByte('\r')
		case e == 't':
			b.WriteByte('\t')
		case e == 'v':
			b.WriteByte('\v')
		case e == '\'' || e == '"' || e == '\\' || e == '?':
			b.WriteByte(e)
		case e == 'x':
			if i+3 >= len(s) {
				return "", i, errors.New(`\x needs two hex digits`)
			}
			hi, lo := hexVal(s[i+2]), hexVal(s[i+3])
			if hi < 0 || lo < 0 {
				return "", i, fmt.Errorf(`\x%c%c is not two hex digits`, s[i+2], s[i+3])
			}
			b.WriteByte(byte(hi<<4 | lo))
			i += 4
			continue
		case e >= '0' && e <= '7':
			v, n := int(e-'0'), 1
			for n < 3 && i+1+n < len(s) && s[i+1+n] >= '0' && s[i+1+n] <= '7' {
				v = v<<3 | int(s[i+1+n]-'0')
				n++
			}
			b.WriteByte(byte(v)) // kj keeps a char: \777 is 0xff
			i += 1 + n
			continue
		default:
			return "", i, fmt.Errorf(`\%c is not an escape`, e)
		}
		i += 2
	}
	return "", i, errors.New("unterminated literal")
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// capnpTok is one token of a capnp text config: kind 's' (a string
// literal, text decoded), 'i' (identifier), 'n' (number) or 'p' (one of
// ()[]{},; or a run of operator characters, as the lexer groups them).
type capnpTok struct {
	kind byte
	text string
}

// capnpTokens tokenizes a whole config: whitespace and '#' comments are
// dropped, string literals are decoded with capnpUnquote. Any byte the
// grammar has no token for is an error, as is a literal that does not end.
func capnpTokens(src string) ([]capnpTok, error) {
	var out []capnpTok
	isIdent := func(c byte, first bool) bool {
		return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (!first && c >= '0' && c <= '9')
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"':
			v, n, err := capnpUnquote(src[i:])
			if err != nil {
				return nil, fmt.Errorf("byte %d: %v", i, err)
			}
			out = append(out, capnpTok{'s', v})
			i += n
		case isIdent(c, true):
			j := i + 1
			for j < len(src) && isIdent(src[j], false) {
				j++
			}
			out = append(out, capnpTok{'i', src[i:j]})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(src) && (isIdent(src[j], false) || src[j] == '.') {
				j++
			}
			out = append(out, capnpTok{'n', src[i:j]})
			i = j
		case strings.IndexByte("()[]{},;", c) >= 0:
			out = append(out, capnpTok{'p', src[i : i+1]})
			i++
		case strings.IndexByte("!$%&*+-./:<=>?@^|~", c) >= 0:
			j := i + 1
			for j < len(src) && strings.IndexByte("!$%&*+-./:<=>?@^|~", src[j]) >= 0 {
				j++
			}
			out = append(out, capnpTok{'p', src[i:j]})
			i = j
		default:
			return nil, fmt.Errorf("byte %d: %#x is not capnp text", i, c)
		}
	}
	return out, nil
}

// FuzzCapnpQuote: for every string, cq's output is one complete capnp
// string literal under the grammar (nothing before or after it, no
// unescaped '"' ending it early, no raw control byte, so no raw newline)
// and it decodes back to exactly the input.
func FuzzCapnpQuote(f *testing.F) {
	for _, s := range CapnpQuoteSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q := cq(s)
		for i := 0; i < len(q); i++ {
			if q[i] < 0x20 || q[i] == 0x7f {
				t.Fatalf("cq(%q) = %q has a raw control byte %#x at %d", s, q, q[i], i)
			}
		}
		got, n, err := capnpUnquote(q)
		if err != nil {
			t.Fatalf("cq(%q) = %q is not a capnp string literal: %v", s, q, err)
		}
		if n != len(q) {
			t.Fatalf("cq(%q) = %q: the literal ends after %d of %d bytes (an unescaped quote)", s, q, n, len(q))
		}
		if got != s {
			t.Fatalf("cq(%q) = %q reads back as %q", s, q, got)
		}
	})
}

// Placeholders the baseline config of FuzzGenerateConfig is built from;
// each stands where one tenant string goes and nowhere else.
const (
	phVar   = "Zqvar"
	phVal   = "zqval"
	phClass = "Zqclass"
	phBind  = "Zqbind"
	phMod   = "zqmod"
)

// fuzzBundleFiles is a one-class, one-binding, one-var app whose var
// value is a pretty-printed object (raw newlines in the JSON hostd quotes
// into the config) and one extra text module under m/.
func fuzzBundleFiles(varName, varValue, class, binding, modPath string) map[string][]byte {
	jq := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	wr := `{
  "name": "w",
  "main": "index.js",
  "compatibility_date": "2026-04-01",
  "vars": {` + jq(varName) + `: {
    "k": ` + jq(varValue) + `
  }},
  "durable_objects": {"bindings": [{"name": ` + jq(binding) + `, "class_name": ` + jq(class) + `}]}
}`
	return map[string][]byte{
		"index.js":       []byte("export default {}"),
		"wrangler.jsonc": []byte(wr),
		modPath:          []byte("m"),
	}
}

// fuzzGenerate parses and generates files into a fresh directory and
// tokenizes the config. refused is the Parse or Generate error (an input
// the pipeline turns away); any other error is the oracle failing.
func fuzzGenerate(t testing.TB, files map[string][]byte) (toks []capnpTok, dir, mac string, refused, err error) {
	app, err := bundle.Parse(files)
	if err != nil {
		return nil, "", "", err, nil
	}
	dir = filepath.Join(t.TempDir(), "i")
	res, err := Generate(app, Options{Dir: dir, DOStorage: filepath.Join(dir, "do"), DeploymentID: "d1", Workload: "w"})
	if err != nil {
		return nil, "", "", err, nil
	}
	b, err := os.ReadFile(res.Config)
	if err != nil {
		return nil, "", "", nil, err
	}
	toks, err = capnpTokens(string(b))
	if err != nil {
		return nil, "", "", nil, fmt.Errorf("config.capnp does not tokenize: %v\n%s", err, b)
	}
	return toks, dir, res.MACKey, nil, nil
}

// unpackSafe is bundle.Unpack's rule for a tar path (bundle.go): the
// module names Generate ever sees are these.
func unpackSafe(p string) bool {
	return p != "." && !strings.HasPrefix(p, "../") && p != ".." && !path.IsAbs(p) && !strings.Contains(p, "\\") && !strings.ContainsAny(p, "\"\n\r\x00")
}

// jsonRoundTrip is what a string becomes after wrangler.jsonc carries it:
// json.Marshal replaces invalid UTF-8 with U+FFFD.
func jsonRoundTrip(s string) string {
	b, _ := json.Marshal(s)
	var out string
	json.Unmarshal(b, &out)
	return out
}

// FuzzGenerateConfig: with tenant-chosen var name and value, class name,
// binding name and module path, the generated config.capnp tokenizes, has
// exactly the token skeleton of the config generated from safe names (no
// field appears or disappears, no identifier or punctuation changes), every
// string literal is the baseline's with the tenant strings substituted
// (one literal per field), every `embed` names a file Generate wrote, and
// a name Generate accepts is an identifier (the validators hold).
func FuzzGenerateConfig(f *testing.F) {
	base, baseDir, baseMAC, refused, err := fuzzGenerate(f, fuzzBundleFiles(phVar, phVal, phClass, phBind, "m/"+phMod+".txt"))
	if refused != nil || err != nil {
		f.Fatalf("baseline: %v %v", refused, err)
	}
	f.Add("GOOD", "plain", "Room", "ROOM", "notes")
	f.Add("GOOD", capnpEvil, capnpEvil, capnpEvil, capnpEvil)
	f.Add("V", "http://x /* y */ // z", "Room", "ROOM", "x")
	f.Add(`A"B`, "x", "Room", "ROOM", "x")
	f.Add("__TW_X", "x", "Room", "ROOM", "x")
	f.Add("V", "line1\nline2\ttab\r\n", "Room", "ROOM", "x#y")
	f.Add("V", "héllo ✓ 日本語 😀", "Room", "ROOM", "ünïcödé")
	f.Add("V", `\x41\n\101`, "Room", "ROOM", "x'y")
	f.Add("V", "x", "Host_Evil", "ROOM", "x")
	f.Add("V", "x", "Room", "__TW", "x")
	f.Add("V", "x", "Room", "ROOM", "../up")
	f.Add("V", "x", "Room", "ROOM", "\x01ctl\x7f")
	f.Add("V", "", "Room", "ROOM", "")
	f.Add("$", "\xff\xfe", "$", "$", "a b/c")
	f.Add("V", "\u2028\u2029", "Room", "ROOM", "x")
	f.Fuzz(func(t *testing.T, varName, varValue, class, binding, modStem string) {
		varName, class, binding = jsonRoundTrip(varName), jsonRoundTrip(class), jsonRoundTrip(binding)
		// The extra module sorts after index.js (m/ > i) so the module
		// lists keep their order, and it is a path Unpack would deliver.
		modPath := path.Clean("m/" + modStem + ".txt")
		if !strings.HasPrefix(modPath, "m/") || !unpackSafe(modPath) {
			return
		}
		files := fuzzBundleFiles(varName, varValue, class, binding, modPath)
		toks, dir, mac, refused, err := fuzzGenerate(t, files)
		if err != nil {
			t.Fatal(err)
		}
		if refused != nil {
			return
		}
		for _, n := range []string{varName, class, binding} {
			if !fuzzIdentRE.MatchString(n) || strings.HasPrefix(n, "__TW") || strings.HasPrefix(n, "Host_") {
				t.Fatalf("Generate accepted the name %q (var %q, class %q, binding %q); only identifiers outside the reserved prefixes may reach the config", n, varName, class, binding)
			}
		}
		if len(toks) != len(base) {
			t.Fatalf("the config has %d tokens, the baseline %d: a field appeared or vanished\nvar %q = %q class %q binding %q module %q", len(toks), len(base), varName, varValue, class, binding, modPath)
		}
		jv, _ := json.Marshal(varValue)
		rep := strings.NewReplacer(phVar, varName, `"`+phVal+`"`, string(jv), phClass, class, phBind, binding, phMod, strings.TrimSuffix(strings.TrimPrefix(modPath, "m/"), ".txt"))
		for i, bt := range base {
			gt := toks[i]
			if bt.kind != gt.kind || (bt.kind != 's' && bt.text != gt.text) {
				t.Fatalf("token %d is %c %q, the baseline's is %c %q (var %q = %q class %q binding %q module %q)", i, gt.kind, gt.text, bt.kind, bt.text, varName, varValue, class, binding, modPath)
			}
			if bt.kind != 's' {
				continue
			}
			want := rep.Replace(bt.text)
			switch {
			case bt.text == baseMAC:
				want = mac
			case strings.Contains(bt.text, baseDir):
				want = strings.ReplaceAll(bt.text, baseDir, dir)
			}
			if gt.text != want {
				t.Fatalf("string literal %d is %q, want %q (baseline %q; var %q = %q class %q binding %q module %q)", i, gt.text, want, bt.text, varName, varValue, class, binding, modPath)
			}
			if i > 0 && toks[i-1].kind == 'i' && toks[i-1].text == "embed" {
				if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(gt.text))); err != nil {
					t.Fatalf("embed %q names a file Generate did not write: %v", gt.text, err)
				}
			}
		}
	})
}

// fuzzIdentRE is the identifier rule bundle.Parse applies to class and
// binding names and Generate to var names (bundle.go identRE, gen.go).
var fuzzIdentRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
