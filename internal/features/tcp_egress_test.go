package features

import (
	"slices"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// TestRequiredTCPEgress (issue #914): a bundle that sets
// tailnet.egress.tcp, to allow sockets or to narrow them, needs a host
// that reads it; an older host ignores the key and allows every socket.
func TestRequiredTCPEgress(t *testing.T) {
	for cfg, want := range map[string]bool{
		`{"tailnet":{"tags":["tag:app"]}}`:                                                 false,
		`{"tailnet":{"tags":["tag:app"],"egress":{"internet":["db.example:5432"]}}}`:       false,
		`{"tailnet":{"tags":["tag:app"],"egress":{"tcp":true}}}`:                           true,
		`{"tailnet":{"tags":["tag:app"],"egress":{"tcp":false}}}`:                          true,
		`{"tailnet":{"tags":["tag:app"],"egress":{"tcp":["db.example:5432"]}}}`:            true,
		`{"tailnet":{"tags":["tag:app"],"egress":{"internet":true,"tcp":["db.example"]}}}`: true,
	} {
		b, err := bundle.Pack(map[string][]byte{
			"wrangler.jsonc":  []byte(`{"name":"app","main":"index.js","compatibility_date":"2026-04-01"}`),
			"index.js":        []byte(`export default { fetch() { return new Response("ok") } }`),
			"tailworks.jsonc": []byte(cfg),
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(RequiredByBundle(b), TCPEgress); got != want {
			t.Errorf("%s: requires tcp-egress = %v, want %v", cfg, got, want)
		}
	}
	if !slices.Contains(Host(), TCPEgress) {
		t.Error("hosts must advertise tcp-egress")
	}
}
