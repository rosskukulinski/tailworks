package bundle

import (
	"slices"
	"strings"
	"testing"
)

// TestTCPEgress (issue #914): tailnet.egress.tcp parses like
// tailnet.egress.internet (true, false, a list of host[:port] entries),
// is off when absent, false or empty, and reaches the App.
func TestTCPEgress(t *testing.T) {
	for _, c := range []struct {
		name, jsonc string
		set, on     bool
		allow       []string
	}{
		{"absent", `{"tailnet": {}}`, false, false, nil},
		{"egress without tcp", `{"tailnet": {"egress": {"internet": true}}}`, false, false, nil},
		{"true", `{"tailnet": {"egress": {"tcp": true}}}`, true, true, nil},
		{"false", `{"tailnet": {"egress": {"tcp": false}}}`, true, false, nil},
		{"empty", `{"tailnet": {"egress": {"tcp": []}}}`, true, false, []string{}},
		{"list", `{"tailnet": {"egress": {"tcp": ["db.example.com:5432", "*.redis.example", "203.0.113.0/24"]}}}`, true, true,
			[]string{"db.example.com:5432", "*.redis.example", "203.0.113.0/24"}},
	} {
		var tc twConfig
		if err := UnmarshalJSONC([]byte(c.jsonc), &tc); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		te := tc.Tailnet.Egress.TCP
		if te.Set != c.set || te.On() != c.on || !slices.Equal(te.Allow(), c.allow) {
			t.Errorf("%s: set=%v on=%v allow=%v", c.name, te.Set, te.On(), te.Allow())
		}
	}
	for _, bad := range []string{`"x"`, `["db.example.com:0"]`, `["db.example.com:70000"]`, `["[fe80::1%eth0]:5432"]`, `{"host": "x"}`} {
		var tc twConfig
		err := UnmarshalJSONC([]byte(`{"tailnet": {"egress": {"tcp": `+bad+`}}}`), &tc)
		if err == nil || !strings.Contains(err.Error(), "tailnet.egress.tcp") {
			t.Errorf("%s: err = %v, want a tailnet.egress.tcp error", bad, err)
		}
	}
	// The setting reaches the parsed app, for workerd and Node bundles,
	// next to tailnet.egress.internet.
	wd, err := Parse(map[string][]byte{
		"wrangler.jsonc":  []byte(`{"name":"app","main":"index.js"}`),
		"index.js":        []byte(`export default {}`),
		"tailworks.jsonc": []byte(`{"tailnet": {"egress": {"internet": ["db.example.com:5432"], "tcp": ["db.example.com:5432"]}}}`),
	})
	if err != nil || !wd.TCP.On() || !slices.Equal(wd.TCP.Allow(), []string{"db.example.com:5432"}) || !slices.Equal(wd.Internet.WorkerAllow(), []string{"db.example.com:5432"}) {
		t.Fatalf("workerd bundle: %+v %v", wd, err)
	}
	nd, err := Parse(map[string][]byte{
		"tailworks.jsonc": []byte(`{"name":"app","runtime":"node","main":"server.js","tailnet": {"egress": {"tcp": true}}}`),
		"server.js":       []byte(`console.log("hi")`),
	})
	if err != nil || !nd.TCP.On() || nd.TCP.Allow() != nil {
		t.Fatalf("node bundle: %+v %v", nd, err)
	}
	if a, err := Parse(map[string][]byte{
		"wrangler.jsonc": []byte(`{"name":"app","main":"index.js"}`),
		"index.js":       []byte(`export default {}`),
	}); err != nil || a.TCP.Set || a.TCP.On() {
		t.Fatalf("no tailworks.jsonc: tcp must be off: %+v %v", a.TCP, err)
	}
}
