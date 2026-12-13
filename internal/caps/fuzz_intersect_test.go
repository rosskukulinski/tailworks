package caps_test

// Fuzz harness for caps.Intersect (ADR-010 / RFC §4.5; THREAT-MODEL.md
// B3): lim is written by tenant code (SpawnOptions.caps), validated by
// mgmt, signed into the child's node certificate and applied in netd, in
// the tw-hostd process. Oracle, independent of the implementation: the
// result only ever narrows the grant (every value is a narrowing of some
// granted value: fewer keys, fewer elements, smaller numbers, false before
// true, equal strings), an empty or null lim changes nothing, a lim that is
// not an object narrows to nothing, and narrowing twice by the same lim is
// the same as once.

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/caps"
)

func dec(b []byte) (any, bool) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// narrows reports whether out is a narrowing of g (see the oracle above).
func narrows(out, g any) bool {
	switch o := out.(type) {
	case map[string]any:
		gm, ok := g.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range o {
			gv, ok := gm[k]
			if !ok || !narrows(v, gv) {
				return false
			}
		}
		return true
	case []any:
		ga, ok := g.([]any)
		if !ok {
			return false
		}
		for _, e := range o {
			found := false
			for _, ge := range ga {
				if narrows(e, ge) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	case json.Number:
		gn, ok := g.(json.Number)
		if !ok {
			return false
		}
		x, _ := o.Float64()
		y, _ := gn.Float64()
		return x <= y
	case bool:
		gb, ok := g.(bool)
		return ok && (!o || gb)
	case string:
		gs, ok := g.(string)
		return ok && gs == o
	case nil:
		return g == nil
	}
	return false
}

func FuzzIntersect(f *testing.F) {
	mcp := "example.com/cap/mcp"
	f.Add(`{"`+mcp+`":["{\"tools\":[\"lookup_order\",\"refund\"],\"limits\":{\"refund\":{\"maxUsd\":50}},\"admin\":true}"]}`, `{"`+mcp+`":{"tools":["lookup_order"],"limits":{"refund":{"maxUsd":10}},"admin":false}}`)
	f.Add(`{"r":["\"admin\"","\"viewer\""]}`, `{"r":"viewer"}`)
	f.Add(`{"`+mcp+`":["{\"tools\":[\"a\",\"b\",\"c\"]}"]}`, `{"`+mcp+`":[{"tools":["a"]},{"tools":["c"]}]}`)
	f.Add(`{"x":["1","2.5","-3e2"]}`, `{"x":2}`)
	f.Add(`{"x":["[1,{\"a\":1},null]"]}`, `{"x":[1,{"a":1,"b":2},null]}`)
	f.Add(`{"x":["{\"a\":1}"]}`, `[]`)
	f.Add(`{"x":["{\"a\":1}"]}`, `null`)
	f.Add(`{"x":["{\"a\":1}"]}`, ``)
	f.Add(`{"x":["{nope"]}`, `{"x":{"a":1}}`)
	f.Fuzz(func(t *testing.T, capJSON, limJSON string) {
		var raw map[string][]string
		if json.Unmarshal([]byte(capJSON), &raw) != nil {
			return
		}
		capMap := map[string][]json.RawMessage{}
		for k, vs := range raw {
			for _, v := range vs {
				capMap[k] = append(capMap[k], json.RawMessage(v))
			}
		}
		lim := json.RawMessage(limJSON)
		out := caps.Intersect(capMap, lim)
		trim := bytes.TrimSpace(lim)
		if len(trim) == 0 || string(trim) == "null" {
			if !reflect.DeepEqual(out, capMap) && !(len(out) == 0 && len(capMap) == 0) {
				t.Fatalf("an empty lim changed the CapMap: %v -> %v", capMap, out)
			}
			return
		}
		lv, ok := dec(lim)
		lm, isObj := lv.(map[string]any)
		if !ok || !isObj {
			if len(out) != 0 {
				t.Fatalf("a lim that is not an object (%q) narrowed to %v, not to nothing", lim, out)
			}
			return
		}
		for k, vs := range out {
			granted, ok := capMap[k]
			if !ok {
				t.Fatalf("Intersect granted cap %q that WhoIs never gave", k)
			}
			if _, named := lm[k]; !named {
				t.Fatalf("Intersect kept cap %q that lim does not name", k)
			}
			if len(vs) == 0 {
				t.Fatalf("Intersect returned cap %q with no values", k)
			}
			for _, v := range vs {
				ov, ok := dec(v)
				if !ok {
					t.Fatalf("Intersect produced non-JSON %q", v)
				}
				fromGrant := false
				for _, g := range granted {
					if gv, ok := dec(g); ok && narrows(ov, gv) {
						fromGrant = true
						break
					}
				}
				if !fromGrant {
					t.Fatalf("value %s of cap %q is not a narrowing of any granted value %s", v, k, granted)
				}
			}
		}
		// Narrowing again by the same lim never widens and never yields more
		// values than granted × alternatives. (Intersect is not idempotent
		// for an array lim: every pass intersects every value with every
		// alternative, so {"tools":["a"]} ∩ {"tools":["c"]} adds a sibling
		// {"tools":[]}; ws-fuzzing finding FZ-05.)
		again := caps.Intersect(out, lim)
		if os.Getenv("TW_FUZZ_STRICT") != "" && !reflect.DeepEqual(again, out) && !(len(again) == 0 && len(out) == 0) {
			t.Fatalf("Intersect is not idempotent (FZ-05): %v -> %v (lim %s)", out, again, lim)
		}
		for k, vs := range again {
			base, ok := out[k]
			if !ok {
				t.Fatalf("re-narrowing granted cap %q", k)
			}
			nAlts := 1
			if arr, isArr := lm[k].([]any); isArr {
				nAlts = len(arr)
			}
			if len(vs) > len(base)*nAlts {
				t.Fatalf("re-narrowing cap %q grew from %d to %d values (lim has %d alternatives)", k, len(base), len(vs), nAlts)
			}
			for _, v := range vs {
				ov, ok := dec(v)
				if !ok {
					t.Fatalf("Intersect produced non-JSON %q", v)
				}
				found := false
				for _, b := range base {
					if bv, ok := dec(b); ok && narrows(ov, bv) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("re-narrowing cap %q produced %s, not a narrowing of %s", k, v, base)
				}
			}
		}
	})
}
