// Package caps narrows a receiver's capability map by a node certificate's
// `lim` (RFC §4.5: effective = union(CapMap values) ∩ cert.lim; lim only
// narrows, never grants).
//
// CapMap is what WhoIs returns: {capName: [granted values...]}. lim is the
// SpawnOptions.caps object mgmt validated at spawn ({capName: value} or
// {capName: [alternatives]}). The rules, per cap:
//
//   - a cap absent from lim is dropped entirely (a narrowed child holds only
//     what its spawner named);
//   - each granted value is intersected with each lim alternative; the
//     non-empty results are the child's values for that cap;
//   - objects intersect key-wise: keys only in lim are dropped (lim can't
//     grant), keys only in the grant are kept (lim did not narrow them),
//     keys in both recurse;
//   - arrays intersect as sets (an element survives if it is JSON-equal to a
//     lim element, or is an object whose intersection with some lim element
//     is non-empty);
//   - numbers take the min, bools AND, strings must be equal;
//   - a type mismatch, or an empty intersection, drops the value;
//   - a result value that is a same-shape narrowing of another result value
//     for the same cap (same object keys at every level, a subset of its
//     array elements, numbers no larger, false where the other is true,
//     equal strings) is dropped, since it grants nothing the other does not;
//     of two values that narrow each other the first is kept. Without this,
//     narrowing twice by an array lim adds siblings such as {"tools":[]}
//     ({"tools":["a"]} ∩ {"tools":["c"]}), so the rule makes Intersect
//     idempotent: Intersect(Intersect(m, lim), lim) == Intersect(m, lim).
//
// A nil/empty lim means "not narrowed": the CapMap is returned unchanged.
package caps

import (
	"bytes"
	"encoding/json"
)

// Intersect returns CapMap ∩ lim as described above. The result never
// aliases the input.
func Intersect(capMap map[string][]json.RawMessage, lim json.RawMessage) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	for k, vs := range capMap {
		out[k] = append([]json.RawMessage(nil), vs...)
	}
	if len(bytes.TrimSpace(lim)) == 0 || string(bytes.TrimSpace(lim)) == "null" {
		return out
	}
	var l map[string]any
	if err := decode(lim, &l); err != nil {
		// An unparseable lim narrows to nothing: fail closed.
		return map[string][]json.RawMessage{}
	}
	narrowed := map[string][]json.RawMessage{}
	for name, granted := range capMap {
		lv, ok := l[name]
		if !ok {
			continue
		}
		alts := []any{lv}
		if arr, isArr := lv.([]any); isArr {
			alts = arr
		}
		var vals []json.RawMessage
		var decoded []any
		for _, raw := range granted {
			var g any
			if err := decode(raw, &g); err != nil {
				continue
			}
			for _, alt := range alts {
				if r, ok := intersect(g, alt); ok {
					b, _ := json.Marshal(r)
					if !containsRaw(vals, b) {
						vals = append(vals, b)
						decoded = append(decoded, r)
					}
				}
			}
		}
		vals = dropSubsumed(vals, decoded)
		if len(vals) > 0 {
			narrowed[name] = vals
		}
	}
	return narrowed
}

// dropSubsumed removes every value that is a same-shape narrowing of
// another retained value (see the package comment). Of two values that
// narrow each other, the earlier one is kept. Order is otherwise preserved.
func dropSubsumed(vals []json.RawMessage, decoded []any) []json.RawMessage {
	if len(vals) < 2 {
		return vals
	}
	var out []json.RawMessage
	for i, v := range decoded {
		subsumed := false
		for j, w := range decoded {
			if i == j || !sameShapeNarrows(v, w) {
				continue
			}
			if j < i || !sameShapeNarrows(w, v) {
				subsumed = true
				break
			}
		}
		if !subsumed {
			out = append(out, vals[i])
		}
	}
	return out
}

// sameShapeNarrows reports whether v grants no more than w with the same
// shape: equal object key sets (recursively), every array element a
// narrowing of some element of w, a number no larger, false where w is
// true, an equal string. Values of different shapes are never compared, so
// a value with fewer object keys (which may mean "unconstrained" to the
// application) is never dropped in favour of one with more.
func sameShapeNarrows(v, w any) bool {
	switch vv := v.(type) {
	case map[string]any:
		wv, ok := w.(map[string]any)
		if !ok || len(vv) != len(wv) {
			return false
		}
		for k, x := range vv {
			y, ok := wv[k]
			if !ok || !sameShapeNarrows(x, y) {
				return false
			}
		}
		return true
	case []any:
		wv, ok := w.([]any)
		if !ok {
			return false
		}
		for _, e := range vv {
			found := false
			for _, we := range wv {
				if sameShapeNarrows(e, we) {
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
		wv, ok := w.(json.Number)
		if !ok {
			return false
		}
		x, _ := vv.Float64()
		y, _ := wv.Float64()
		return x <= y
	case bool:
		wv, ok := w.(bool)
		return ok && (!vv || wv)
	case string:
		wv, ok := w.(string)
		return ok && vv == wv
	case nil:
		return w == nil
	}
	return false
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

func containsRaw(list []json.RawMessage, b []byte) bool {
	for _, x := range list {
		if bytes.Equal(x, b) {
			return true
		}
	}
	return false
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// intersect returns g ∩ l and whether the result is non-empty.
func intersect(g, l any) (any, bool) {
	switch gv := g.(type) {
	case map[string]any:
		lv, ok := l.(map[string]any)
		if !ok {
			return nil, false
		}
		out := map[string]any{}
		for k, v := range gv {
			lk, has := lv[k]
			if !has {
				out[k] = v // lim did not narrow this key
				continue
			}
			r, ok := intersect(v, lk)
			if !ok {
				return nil, false // a named key narrowed to nothing: no value survives
			}
			out[k] = r
		}
		return out, true
	case []any:
		lv, ok := l.([]any)
		if !ok {
			return nil, false
		}
		out := []any{}
		for _, e := range gv {
			for _, le := range lv {
				if jsonEqual(e, le) {
					out = append(out, e)
					break
				}
				if _, isObj := e.(map[string]any); isObj {
					if r, ok := intersect(e, le); ok {
						out = append(out, r)
						break
					}
				}
			}
		}
		return out, true // an empty list is a valid (maximally narrowed) value
	case json.Number:
		lv, ok := l.(json.Number)
		if !ok {
			return nil, false
		}
		x, _ := gv.Float64()
		y, _ := lv.Float64()
		if y < x {
			return lv, true
		}
		return gv, true
	case bool:
		lv, ok := l.(bool)
		if !ok {
			return nil, false
		}
		return gv && lv, true
	case string:
		lv, ok := l.(string)
		if !ok || lv != gv {
			return nil, false
		}
		return gv, true
	case nil:
		return nil, l == nil
	}
	return nil, false
}
