package hostd_test

import (
	"reflect"
	"testing"
)

// assertNoCfGeo checks a pubprobe response (who(): cfKeys, cfGeo): a
// tailnet request gets none of Cloudflare's request.cf geolocation fields
// (country, colo, latitude, ...), and neither does a public one on a host
// without a GeoIP database, so they must be absent (undefined), never "" or
// 0, and ported code can feature-detect them (#302, docs/COMPAT.md#fetch).
func assertNoCfGeo(t *testing.T, where string, r map[string]any) {
	t.Helper()
	assertCfGeo(t, where, r, nil)
}

// assertCfGeo checks that a pubprobe response's request.cf geolocation
// fields (who(): geo) are exactly want (ADR-geoip): the GeoIP lookup of a
// public request's client, with every other geo field absent.
func assertCfGeo(t *testing.T, where string, r map[string]any, want map[string]any) {
	t.Helper()
	keys, ok := r["cfKeys"].([]any)
	if !ok || len(keys) == 0 {
		t.Fatalf("%s: no request.cf keys reported: %s", where, js(r))
	}
	if geo, _ := r["cfGeo"].([]any); len(want) == 0 && len(geo) != 0 {
		t.Errorf("%s: request.cf has geo fields %v (want none; keys %v)", where, geo, keys)
	} else if got, _ := r["geo"].(map[string]any); len(want) != 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("%s: request.cf geo fields %v, want %v (keys %v)", where, got, want, keys)
	}
	t.Logf("%s: request.cf keys %v", where, keys)
}
