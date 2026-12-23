// Package geoiptest writes small GeoIP2-City-shaped MaxMind DB files for
// tests (the release's DB-IP City Lite file is not in the repository).
package geoiptest

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

// Place is one network's record. Zero fields are left out of the record,
// as a database without them would.
type Place struct {
	Continent  string
	Country    string
	EU         bool
	Region     string
	RegionCode string
	City       string
	Postal     string
	TimeZone   string
	MetroCode  uint16
	Lat, Lon   float64
	NoLocation bool // no location map at all
}

// Write writes a database with one record per CIDR to a new file under
// t.TempDir() and returns its path. dbType is the metadata's database_type
// (e.g. "DBIP-City-Lite").
func Write(t testing.TB, dbType string, nets map[string]Place) string {
	t.Helper()
	recs := map[string]mmdbtype.Map{}
	for cidr, p := range nets {
		recs[cidr] = record(p)
	}
	return write(t, dbType, recs)
}

// IPinfo is one network's record in IPinfo Lite's flat layout.
type IPinfo struct {
	Country, CountryCode, Continent, ContinentCode, ASN, ASName, ASDomain string
}

// WriteIPinfo writes an IPinfo Lite-shaped database (flat keys) and
// returns its path.
func WriteIPinfo(t testing.TB, nets map[string]IPinfo) string {
	t.Helper()
	recs := map[string]mmdbtype.Map{}
	for cidr, p := range nets {
		recs[cidr] = mmdbtype.Map{
			"country": mmdbtype.String(p.Country), "country_code": mmdbtype.String(p.CountryCode),
			"continent": mmdbtype.String(p.Continent), "continent_code": mmdbtype.String(p.ContinentCode),
			"asn": mmdbtype.String(p.ASN), "as_name": mmdbtype.String(p.ASName), "as_domain": mmdbtype.String(p.ASDomain),
		}
	}
	return write(t, "ipinfo lite.mmdb", recs)
}

func write(t testing.TB, dbType string, nets map[string]mmdbtype.Map) string {
	t.Helper()
	tree, err := mmdbwriter.New(mmdbwriter.Options{
		DatabaseType:            dbType,
		RecordSize:              28,
		IncludeReservedNetworks: true, // tests use documentation ranges (203.0.113.0/24)
	})
	if err != nil {
		t.Fatal(err)
	}
	for cidr, p := range nets {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		if err := tree.Insert(n, p); err != nil {
			t.Fatalf("insert %s: %v", cidr, err)
		}
	}
	path := filepath.Join(t.TempDir(), "geo.mmdb")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tree.WriteTo(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func names(s string) mmdbtype.Map {
	return mmdbtype.Map{"names": mmdbtype.Map{"en": mmdbtype.String(s)}}
}

func record(p Place) mmdbtype.Map {
	m := mmdbtype.Map{}
	if p.City != "" {
		m["city"] = names(p.City)
	}
	if p.Continent != "" {
		m["continent"] = mmdbtype.Map{"code": mmdbtype.String(p.Continent)}
	}
	if p.Country != "" {
		m["country"] = mmdbtype.Map{"iso_code": mmdbtype.String(p.Country), "is_in_european_union": mmdbtype.Bool(p.EU)}
	}
	if !p.NoLocation {
		loc := mmdbtype.Map{"latitude": mmdbtype.Float64(p.Lat), "longitude": mmdbtype.Float64(p.Lon)}
		if p.TimeZone != "" {
			loc["time_zone"] = mmdbtype.String(p.TimeZone)
		}
		if p.MetroCode != 0 {
			loc["metro_code"] = mmdbtype.Uint16(p.MetroCode)
		}
		m["location"] = loc
	}
	if p.Postal != "" {
		m["postal"] = mmdbtype.Map{"code": mmdbtype.String(p.Postal)}
	}
	if p.Region != "" {
		sub := names(p.Region)
		if p.RegionCode != "" {
			sub["iso_code"] = mmdbtype.String(p.RegionCode)
		}
		m["subdivisions"] = mmdbtype.Slice{sub}
	}
	return m
}
