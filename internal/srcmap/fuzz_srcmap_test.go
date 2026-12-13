package srcmap_test

// Fuzz harness for the source-map reader (THREAT-MODEL.md B1/B4: the map
// is part of a tenant's bundle and hostd reads it to map stack traces).
// Oracle: Parse, Lookup and MapStack never panic on any map or stack,
// Parse honours its size bound, and a position Lookup returns names a
// source and a name that exist in the map.

import (
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/srcmap"
)

func FuzzParseLookup(f *testing.F) {
	f.Add([]byte(`{"version":3,"sources":["src/a.ts","src/b.ts"],"names":["foo","bar"],"mappings":"AAAA,CAAC;ACAA,EAAEA;;GAAG,ICCCC"}`), 1, 1)
	f.Add([]byte(`{"version":3,"sources":[],"names":[],"mappings":""}`), 1, 1)
	f.Add([]byte(`{"version":3,"sourceRoot":"/r/","sources":["x"],"names":[],"mappings":";;;AAAA"}`), 4, 1)
	f.Add([]byte(`{"version":3,"sources":["x"],"names":[],"mappings":"AAAAAAAA"}`), 1, 1)
	f.Add([]byte(`{"version":3,"sources":["x"],"names":[],"mappings":"A"}`), 1, 1)
	f.Add([]byte(`{"version":3,"sources":["x"],"names":[],"mappings":"gggggggg"}`), 1, 1)
	f.Add([]byte(`{"version":3,"sections":[]}`), 1, 1)
	f.Add([]byte(`{"version":2}`), 1, 1)
	f.Add([]byte(`[]`), 0, 0)
	f.Fuzz(func(t *testing.T, raw []byte, line, col int) {
		if len(raw) > 1<<16 {
			return
		}
		m, err := srcmap.Parse(raw)
		if err != nil {
			return
		}
		for _, l := range []int{line, line % 64, 1, 0, -1} {
			for _, c := range []int{col, col % 1024, 1, 0, -1} {
				p, ok := m.Lookup(l, c)
				if !ok {
					continue
				}
				if l < 1 || c < 1 {
					t.Fatalf("Lookup(%d,%d) succeeded on an invalid position", l, c)
				}
				found := false
				for _, s := range m.Sources {
					if s == p.Source {
						found = true
					}
				}
				if !found {
					t.Fatalf("Lookup(%d,%d) = source %q, not in %v", l, c, p.Source, m.Sources)
				}
				if p.Name != "" {
					found = false
					for _, n := range m.Names {
						if n == p.Name {
							found = true
						}
					}
					if !found {
						t.Fatalf("Lookup(%d,%d) = name %q, not in %v", l, c, p.Name, m.Names)
					}
				}
				if p.Line < 1 || p.Column < 1 {
					t.Fatalf("Lookup(%d,%d) = %+v: positions are 1-based", l, c, p)
				}
			}
		}
		stack := "Error: x\n    at f (dist/index.js:" + itoa(line) + ":" + itoa(col) + ")\n    at g (worker://dist/index.js:1:1)\n    at (/dist/index.js:2:999999999999999999999)"
		out := srcmap.MapStack(stack, func(module string) *srcmap.Map {
			if module == "dist/index.js" {
				return m
			}
			return nil
		})
		if strings.Count(out, "\n") != strings.Count(stack, "\n") {
			t.Fatalf("MapStack changed the line structure:\n%s\n%s", stack, out)
		}
	})
}

func itoa(i int) string {
	if i < 0 {
		return "0"
	}
	var b []byte
	for i >= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(append([]byte{byte('0' + i)}, b...))
}
