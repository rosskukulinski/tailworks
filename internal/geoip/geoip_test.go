package geoip_test

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/geoip"
	"github.com/rosskukulinski/tailworks/internal/geoip/geoiptest"
)

func TestCF(t *testing.T) {
	path := geoiptest.Write(t, "DBIP-City-Lite", map[string]geoiptest.Place{
		// DB-IP City Lite's shape: no time zone, region code or postal code.
		"203.0.113.0/24": {Continent: "EU", Country: "DE", EU: true, Region: "Hesse", City: "Frankfurt am Main", Lat: 50.1109, Lon: 8.68213},
		"2001:db8::/32":  {Continent: "NA", Country: "US", Region: "California", City: "Mountain View", Lat: 37.422, Lon: -122.085},
		// GeoLite2-City's extra fields.
		"198.51.100.0/24": {Continent: "NA", Country: "US", Region: "Texas", RegionCode: "TX", City: "Austin", Postal: "78701", TimeZone: "America/Chicago", MetroCode: 635, Lat: 30.2713, Lon: -97.7426},
		// A country-only record.
		"192.0.2.0/24": {Country: "FR", Continent: "EU", EU: true, NoLocation: true},
		// Never looked up, whatever the file says.
		"100.64.0.0/10": {Country: "US"},
		"10.0.0.0/8":    {Country: "US"},
	})
	db, err := geoip.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Type != "DBIP-City-Lite" || db.When.IsZero() {
		t.Errorf("metadata: %q %v", db.Type, db.When)
	}
	for _, c := range []struct {
		ip   string
		want map[string]any
	}{
		{"203.0.113.7", map[string]any{"continent": "EU", "country": "DE", "isEUCountry": "1", "region": "Hesse", "city": "Frankfurt am Main", "latitude": "50.11090", "longitude": "8.68213"}},
		{"::ffff:203.0.113.7", map[string]any{"continent": "EU", "country": "DE", "isEUCountry": "1", "region": "Hesse", "city": "Frankfurt am Main", "latitude": "50.11090", "longitude": "8.68213"}},
		{"2001:db8::1", map[string]any{"continent": "NA", "country": "US", "region": "California", "city": "Mountain View", "latitude": "37.42200", "longitude": "-122.08500"}},
		{"198.51.100.1", map[string]any{"continent": "NA", "country": "US", "region": "Texas", "regionCode": "TX", "city": "Austin", "postalCode": "78701", "timezone": "America/Chicago", "metroCode": "635", "latitude": "30.27130", "longitude": "-97.74260"}},
		{"192.0.2.1", map[string]any{"continent": "EU", "country": "FR", "isEUCountry": "1"}},
		{"100.101.102.103", nil},   // a tailnet (CGNAT) address
		{"fd7a:115c:a1e0::1", nil}, // a tailnet IPv6 address
		{"10.1.2.3", nil},
		{"127.0.0.1", nil},
		{"8.8.8.8", nil}, // not in the file
	} {
		got := db.CF(netip.MustParseAddr(c.ip))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.ip, got, c.want)
		}
		for k := range got {
			if !slices.Contains(geoip.Keys, k) {
				t.Errorf("%s: key %q is not in geoip.Keys", c.ip, k)
			}
		}
	}
	var none *geoip.DB
	if none.CF(netip.MustParseAddr("203.0.113.7")) != nil {
		t.Error("a nil DB looked something up")
	}
}

// IPinfo Lite's flat layout: country, continent and the AS, no location.
func TestCFIPinfo(t *testing.T) {
	db, err := geoip.Open(geoiptest.WriteIPinfo(t, map[string]geoiptest.IPinfo{
		"203.0.113.0/24":  {Country: "Germany", CountryCode: "DE", Continent: "Europe", ContinentCode: "EU", ASN: "AS64496", ASName: "Example GmbH", ASDomain: "example.de"},
		"198.51.100.0/24": {Country: "France", CountryCode: "FR", Continent: "Europe", ContinentCode: "EU"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range []struct {
		ip   string
		want map[string]any
	}{
		{"203.0.113.7", map[string]any{"country": "DE", "continent": "EU", "asn": uint64(64496), "asOrganization": "Example GmbH"}},
		{"198.51.100.1", map[string]any{"country": "FR", "continent": "EU"}},
		{"100.101.102.103", nil},
	} {
		got := db.CF(netip.MustParseAddr(c.ip))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.ip, got, c.want)
		}
		for k := range got {
			if !slices.Contains(geoip.Keys, k) {
				t.Errorf("%s: key %q is not in geoip.Keys", c.ip, k)
			}
		}
	}
}

func TestOpenRefuses(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.mmdb")
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := geoip.Open(bad); err == nil {
		t.Error("opened a file that is not a MaxMind DB")
	}
	if _, err := geoip.Open(filepath.Join(t.TempDir(), "missing.mmdb")); err == nil {
		t.Error("opened a missing file")
	}
}
