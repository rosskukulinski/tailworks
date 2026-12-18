package bundle_test

// Fuzz harnesses for the deploy bundle's parsers (THREAT-MODEL.md B4: a
// tenant admin's bundle is parsed by mgmt at the deploy and by hostd on
// every host it is placed on). tailworks.jsonc and wrangler.jsonc are read
// by the CLI (schema.CheckTw), by mgmt and by hostd, all with hujson since
// #922 (audit FZ-02: hostd's own stripper accepted documents hujson
// refuses). FuzzUnmarshalJSONC pins that: hostd's reader accepts exactly
// the documents hujson does, with the same meaning, every valid JSON
// document among them, and what it refuses it refuses with a line and
// column. testdata/fuzz/FuzzUnmarshalJSONC holds the inputs the old
// differential found.

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/tailscale/hujson"
)

// lineColRE: hujson's syntax errors say where ("hujson: line 2, column 1: …").
var lineColRE = regexp.MustCompile(`line [0-9]+, column [0-9]+`)

func FuzzUnmarshalJSONC(f *testing.F) {
	for _, s := range []string{
		`{"a":1}`, `{"a":1,}`, `[1,2,]`, `{"a":"x//y","b":"/*z*/",}`, "{// c\n\"a\":1 /* d */,}", `{"a":"\"//",}`, `{"a":1,,}`, `[,]`, `{,}`, "/* unterminated", "{\"a\":1}//", "{\"a\":1}\n//", "{\"a\":1}\n// end\n", "{\"a\":1}/**/", `{"a":1}/`, `{"a":"\\"}`, `{"a":'x'}`, `{"a":01}`, "", " ", `{"a":[1,/*x*/]}`, "{\"a\":1 // c\r\n}", "\xef\xbb\xbf{}", "{\"a\":\"\xff\"}", `{"tier":"microvm","public":{"routes":["/*"]}}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		var got any
		err := bundle.UnmarshalJSONC([]byte(doc), &got)
		// The CLI's reading: hujson, then encoding/json.
		std, serr := hujson.Standardize([]byte(doc))
		var want any
		werr := serr
		if serr == nil {
			werr = json.Unmarshal(std, &want)
		}
		if bytes.Count([]byte(doc), []byte("["))+bytes.Count([]byte(doc), []byte("{")) > 100_000 || len(doc) > bundle.MaxJSONC {
			// Beyond hostd's bounds (jsonc.go): refused before hujson parses.
			if err == nil {
				t.Fatalf("hostd accepts a %d-byte document", len(doc))
			}
			return
		}
		switch {
		case err == nil && werr != nil:
			t.Fatalf("hostd accepts %q (%v) but the CLI's hujson refuses it: %v", doc, got, werr)
		case err != nil && werr == nil:
			t.Fatalf("the CLI's hujson accepts %q (%v) but hostd refuses it: %v", doc, want, err)
		case err == nil:
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("hostd and hujson read %q differently:\n%v\n%v", doc, got, want)
			}
		case serr != nil:
			// hujson refused: the error says where. (When hujson accepts and
			// encoding/json refuses, a number float64 can't hold, the error
			// is encoding/json's.)
			if !lineColRE.MatchString(err.Error()) {
				t.Fatalf("hostd refuses %q without a line and column: %v", doc, err)
			}
		}
		// JSON is JSONC: a valid JSON document decodes to encoding/json's value.
		if json.Valid([]byte(doc)) {
			var plain any
			if perr := json.Unmarshal([]byte(doc), &plain); perr == nil && (err != nil || !reflect.DeepEqual(got, plain)) {
				t.Fatalf("hostd reads the valid JSON %q as %v, %v; encoding/json reads %v", doc, got, err, plain)
			}
		}
	})
}

func fuzzBundleTar(files map[string][]byte) []byte {
	b, _ := bundle.Pack(files)
	return b
}

// FuzzUnpack: Unpack never panics and Pack∘Unpack is the identity on what
// it accepts; a tar Unpack accepts holds only safe relative paths.
func FuzzUnpack(f *testing.F) {
	f.Add(fuzzBundleTar(map[string][]byte{"wrangler.jsonc": []byte(`{"name":"w","main":"index.js"}`), "index.js": []byte("export default {}")}))
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Name: "../x", Size: 1, Typeflag: tar.TypeReg, Mode: 0o644})
	tw.Write([]byte("x"))
	tw.WriteHeader(&tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	tw.Close()
	f.Add(buf.Bytes())
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		files, err := bundle.Unpack(b)
		if err != nil {
			return
		}
		for p := range files {
			if p == "" || p == "." || p[0] == '/' || bytes.Contains([]byte(p), []byte("..")) || bytes.ContainsAny([]byte(p), "\\\"\n\r\x00") {
				t.Fatalf("Unpack accepted path %q", p)
			}
		}
		again, err := bundle.Unpack(fuzzBundleTar(files))
		if err != nil || !reflect.DeepEqual(again, files) {
			t.Fatalf("Pack/Unpack round trip failed: %v", err)
		}
	})
}

// FuzzParse: bundle.Parse never panics on any wrangler.jsonc and
// tailworks.jsonc pair, and an app it accepts has the configs' name
// unchanged, no reserved binding names and only declared tiers.
//
// Parse does not check the name (issue #1129): hostd parses bundles that
// are already deployed, whose wrangler "name" can differ from the workload
// they run as. tw (checkWorkload), mgmt (the spec patterns and
// workloadNameErr) and hostd/gen check the workload name instead.
func FuzzParse(f *testing.F) {
	f.Add(`{"name":"w","main":"index.js","compatibility_date":"2026-04-01","vars":{"A":"b"},"durable_objects":{"bindings":[{"name":"ROOM","class_name":"Room"}]},"triggers":{"crons":["* * * * *"]}}`,
		`{"tier":"process","tailnet":{"tags":["tag:app"],"objects":{"Room":{"tags":["tag:room"]}},"egress":{"internet":["example.com"]}},"public":{"routes":["/*"]}}`)
	f.Add(`{"name":"w","main":"index.js","kv_namespaces":[{"binding":"KV","id":"x"}],"d1_databases":[{"binding":"DB","database_name":"d"}],"r2_buckets":[{"binding":"B","bucket_name":"b"}],"queues":{"producers":[{"binding":"Q","queue":"q"}]},"assets":{"directory":"./public","binding":"ASSETS"},"services":[{"binding":"S","service":"other"}]}`, ``)
	f.Add(`{"name":"w","main":"index.js","containers":[{"class_name":"Box","image":"ghcr.io/x/y:1"}]}`, `{"runtime":"node","main":"server.js","node":{"listen":"unix"}}`)
	f.Add(``, ``)
	f.Add(`{"name":"../x"}`, `{"tier":"vm"}`)
	f.Add(`{"nAme":"A","mAin":"index.js"}`, ``) // the 2026-12-16 nightly's input (#1129)
	f.Fuzz(func(t *testing.T, wrangler, tw string) {
		files := map[string][]byte{"index.js": []byte("export default {}"), "server.js": []byte("")}
		if wrangler != "" {
			files["wrangler.jsonc"] = []byte(wrangler)
		}
		if tw != "" {
			files["tailworks.jsonc"] = []byte(tw)
		}
		app, err := bundle.Parse(files)
		if err != nil {
			return
		}
		// The name is passed through as written: tailworks.jsonc's, else
		// (workerd only) the wrangler config's.
		var wn, tn struct {
			Name string `json:"name"`
		}
		bundle.UnmarshalJSONC([]byte(wrangler), &wn)
		bundle.UnmarshalJSONC([]byte(tw), &tn)
		want := tn.Name
		if want == "" && app.Runtime != bundle.RuntimeNode {
			want = wn.Name
		}
		if app.Name != want {
			t.Fatalf("Parse named the app %q, want %q (tailworks.jsonc %q, wrangler %q)", app.Name, want, tn.Name, wn.Name)
		}
		for _, d := range app.Bindings {
			if len(d.Name) >= 4 && d.Name[:4] == "__TW" {
				t.Fatalf("Parse accepted reserved binding %q", d.Name)
			}
		}
		for v := range app.Vars {
			if len(v) >= 4 && v[:4] == "__TW" {
				t.Fatalf("Parse accepted reserved var %q", v)
			}
		}
		switch app.Tier {
		case "", bundle.TierProcess, bundle.TierMicroVM:
		default:
			t.Fatalf("Parse accepted tier %q", app.Tier)
		}
	})
}
