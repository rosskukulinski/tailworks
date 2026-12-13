package svcbind_test

// Fuzz harnesses for the service bindings a tenant's wrangler.jsonc
// declares (THREAT-MODEL.md B4; ADR-053). hostd (bundle.Parse) and mgmt
// (which resolves a binding's target) read them through FromWrangler, and
// netd checks the entrypoint and method a call carries with ValidEntrypoint
// and ValidMethod. The oracles: an accepted binding names things the
// documented rules accept (and mgmt's API can address), the list
// round-trips through JSON, and the two Valid* checks are exactly the
// documented rules.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/svcbind"
	"github.com/tailscale/hujson"
)

// jsIdent is a JS identifier (docs/secrets.md, api/openapi.yaml `binding`:
// ^[A-Za-z_$][A-Za-z0-9_$]{0,127}$ when cap is 128; 0 = no cap), by hand.
func jsIdent(s string, cap int) bool {
	if len(s) == 0 || (cap > 0 && len(s) > cap) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '$'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// docWorkload is a workload name as the API documents it
// (api/openapi.yaml `workloadName`: a DNS label, ^[a-z0-9][a-z0-9-]{0,62}$).
func docWorkload(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || (c == '-' && i > 0)) {
			return false
		}
	}
	return true
}

// docEntrypoint: "" (the default export) or an export name: a JS
// identifier that isn't `default` and isn't one hostd generates
// (`__tw*`, ADR-053 §6; `Host_*`, the platform's DO classes).
func docEntrypoint(e string) bool {
	return e == "" || jsIdent(e, 0) && e != "default" && !strings.HasPrefix(e, "__tw") && !strings.HasPrefix(e, "Host_")
}

// reservedMethods are ADR-053 §6's "fetch, constructor, the other handlers,
// __*", spelled out: the Worker and DO handlers, the RPC protocol's own
// members (then, dup, toJSON) and the WorkerEntrypoint fields (ctx, env).
var reservedMethods = map[string]bool{
	"alarm": true, "connect": true, "constructor": true, "ctx": true, "dup": true, "email": true, "env": true, "fetch": true,
	"queue": true, "scheduled": true, "tail": true, "tailStream": true, "test": true, "then": true, "toJSON": true, "trace": true,
	"webSocketClose": true, "webSocketError": true, "webSocketMessage": true,
}

func docMethod(m string) bool {
	return jsIdent(m, 0) && !strings.HasPrefix(m, "__") && !reservedMethods[m]
}

func FuzzValidNames(f *testing.F) {
	for _, s := range []string{"", "default", "Admin", "add", "getUser", "_x", "$y", "fetch", "constructor", "then", "__tw_binding", "__x", "Host_Room", "1a", "a-b", "é", "a b", "x\x00", strings.Repeat("a", 200)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := svcbind.ValidEntrypoint(s), docEntrypoint(s); got != want {
			t.Fatalf("ValidEntrypoint(%q) = %v, the documented rule says %v", s, got, want)
		}
		if got, want := svcbind.ValidMethod(s), docMethod(s); got != want {
			t.Fatalf("ValidMethod(%q) = %v, the documented rule says %v", s, got, want)
		}
	})
}

func FuzzFromWrangler(f *testing.F) {
	for _, s := range []string{
		`{"services":[{"binding":"AUTH","service":"auth"},{"binding":"ADMIN","service":"auth","entrypoint":"Admin"}]}`,
		`{}`,
		`{"services":[]}`,
		`{"services":null}`,
		`{"services":[{"binding":"A","service":"a"},{"binding":"A","service":"b"}]}`,
		`{"services":[{"binding":"A","service":"a","environment":"staging"}]}`,
		`{"services":[{"binding":"A","service":"a","props":{"x":1}}]}`,
		`{"services":[{"binding":"A","service":"a","props":null}]}`,
		`{"services":[{"binding":"A","service":"a-"}]}`,
		`{"services":[{"binding":"` + strings.Repeat("A", 129) + `","service":"a"}]}`,
		`{"services":[{"binding":"A","service":"` + strings.Repeat("a", 63) + `"}]}`,
		"{\n // c\n \"services\": [{\"binding\": \"A\", \"service\": \"a\",},],\n}",
		`{"services":"A"}`,
		``,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		raw, rawErr := svcbind.FromWrangler([]byte(doc)) // any bytes: an error, never a panic
		std, err := hujson.Standardize([]byte(doc))
		if err != nil {
			return
		}
		bs, err := svcbind.FromWrangler(std)
		if err != nil {
			return
		}
		if rawErr == nil && !reflect.DeepEqual(raw, bs) {
			t.Fatalf("plain JSON reads differently raw (%+v) and standardized (%+v)", raw, bs)
		}
		if bs != nil && len(bs) == 0 {
			t.Fatalf("no bindings must be nil, not %#v", bs)
		}
		seen := map[string]bool{}
		for i, b := range bs {
			if !jsIdent(b.Binding, 128) || strings.HasPrefix(b.Binding, "__TW") {
				t.Fatalf("services[%d]: binding %q is not a name the API can address (a JS identifier of at most 128 bytes, not __TW*)", i, b.Binding)
			}
			if seen[b.Binding] {
				t.Fatalf("services[%d]: binding %q twice", i, b.Binding)
			}
			seen[b.Binding] = true
			if !docWorkload(b.Service) {
				t.Fatalf("services[%d]: service %q is not a workload name", i, b.Service)
			}
			if !svcbind.ValidEntrypoint(b.Entrypoint) {
				t.Fatalf("services[%d]: entrypoint %q accepted at deploy but refused on a call", i, b.Entrypoint)
			}
			if svcbind.Find(bs, b.Binding) != &bs[i] {
				t.Fatalf("services[%d]: Find doesn't find %q", i, b.Binding)
			}
		}
		if svcbind.Find(bs, "no such binding") != nil {
			t.Fatal("Find found a binding that isn't there")
		}
		// Round trip: the list mgmt stores is the one it reads back.
		j, err := json.Marshal(struct {
			Services []svcbind.Binding `json:"services"`
		}{bs})
		if err != nil {
			t.Fatal(err)
		}
		again, err := svcbind.FromWrangler(j)
		if err != nil || !reflect.DeepEqual(again, bs) {
			t.Fatalf("FromWrangler(Marshal(bs)) = %+v, %v; bs = %+v", again, err, bs)
		}
	})
}
