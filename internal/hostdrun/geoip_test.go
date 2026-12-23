package hostdrun

import (
	"io"
	"log/slog"
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/geoip/geoiptest"
)

func TestOpenGeoIP(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ip := netip.MustParseAddr("203.0.113.7")

	// off, and the default in a source build (no release beside the test
	// binary): no lookups, no error.
	for _, v := range []string{"off", ""} {
		f, err := openGeoIP(v, log)
		if err != nil || f != nil {
			t.Errorf("-geoip-db %q: %v, lookup set %v", v, err, f != nil)
		}
	}
	// An explicit file must open.
	if _, err := openGeoIP(filepath.Join(t.TempDir(), "missing.mmdb"), log); err == nil {
		t.Error("-geoip-db with a missing file: no error")
	}
	path := geoiptest.Write(t, "DBIP-City-Lite", map[string]geoiptest.Place{
		"203.0.113.0/24": {Continent: "EU", Country: "DE", EU: true, City: "Berlin", Lat: 52.52, Lon: 13.405},
	})
	f, err := openGeoIP(path, log)
	if err != nil || f == nil {
		t.Fatalf("-geoip-db %s: %v", path, err)
	}
	if got := f(ip); got["country"] != "DE" || got["city"] != "Berlin" || got["latitude"] != "52.52000" {
		t.Errorf("lookup: %v", got)
	}
	// Opened once per process.
	a, _ := geoipOpenOnce(path)
	b, _ := geoipOpenOnce(path)
	if a != b {
		t.Error("the same database was opened twice")
	}
}
