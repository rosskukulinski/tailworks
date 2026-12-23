// Package geoip fills Cloudflare's request.cf geolocation fields for public
// (Funnel) requests from an IP geolocation database in MaxMind DB format
// (ADR-geoip, issues #302 and #315).
//
// Releases ship DB-IP's IP to City Lite database (CC BY 4.0, "IP
// geolocation by DB-IP.com") as share/tailworks/geoip/dbip-city-lite.mmdb,
// fetched and checked at release time by scripts/geoip-db.sh. tw-hostd
// opens it read-only (memory-mapped, so it costs page cache rather than
// heap) and hostd looks up requester.ip of each public request. An
// operator can point tw-hostd -geoip-db at any other GeoIP2-City-shaped
// file (a newer DB-IP month, MaxMind GeoLite2-City), or turn it off.
//
// Tailnet callers are never looked up: a 100.x address has no location.
package geoip

import (
	"fmt"
	"net/netip"
	"strconv"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Attribution is the credit DB-IP's licence (CC BY 4.0) asks for wherever
// its data is used.
const Attribution = "IP geolocation by DB-IP.com"

// FileName is the database's name in a release, under share/tailworks/geoip.
const FileName = "dbip-city-lite.mmdb"

// Keys are the request.cf fields a lookup can set, in Cloudflare's names.
// Which ones appear depends on the database: DB-IP City Lite has country,
// continent, isEUCountry, region, city, latitude and longitude; timezone,
// regionCode, postalCode and metroCode come only from a database that has
// them (e.g. GeoLite2-City). colo, asn and asOrganization are never set.
var Keys = []string{
	"city",
	"continent",
	"country",
	"isEUCountry",
	"latitude",
	"longitude",
	"metroCode",
	"postalCode",
	"region",
	"regionCode",
	"timezone",
}

// DB is an open geolocation database. It is safe for concurrent use.
type DB struct {
	r    *maxminddb.Reader
	Type string    // the file's database_type, e.g. "DBIP-City-Lite"
	When time.Time // the file's build time
}

// Open opens path (memory-mapped). It refuses a file that is not a MaxMind
// DB or has no IPv6 tree (an IPv4-only file can't answer IPv6 clients).
func Open(path string) (*DB, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	if r.Metadata.IPVersion != 6 {
		r.Close()
		return nil, fmt.Errorf("%s: an IPv%d database (want IPv6, which also answers IPv4)", path, r.Metadata.IPVersion)
	}
	return &DB{r: r, Type: r.Metadata.DatabaseType, When: r.Metadata.BuildTime().UTC()}, nil
}

// Close unmaps the file.
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	return d.r.Close()
}

// record is the part of a GeoIP2-City-shaped record request.cf uses.
type record struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Continent struct {
		Code string `maxminddb:"code"`
	} `maxminddb:"continent"`
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
		InEU    bool   `maxminddb:"is_in_european_union"`
	} `maxminddb:"country"`
	Location struct {
		Latitude  *float64 `maxminddb:"latitude"`
		Longitude *float64 `maxminddb:"longitude"`
		MetroCode uint     `maxminddb:"metro_code"`
		TimeZone  string   `maxminddb:"time_zone"`
	} `maxminddb:"location"`
	Postal struct {
		Code string `maxminddb:"code"`
	} `maxminddb:"postal"`
	Subdivisions []struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
}

// CF returns the request.cf geolocation fields for ip, with Cloudflare's
// names and types (all strings; isEUCountry is "1" or absent), or nil when
// ip is not a public address or the database has nothing for it. A field
// the database lacks is left out, never set to "" or 0, so code can
// feature-detect it.
func (d *DB) CF(ip netip.Addr) map[string]any {
	if d == nil {
		return nil
	}
	ip = ip.Unmap()
	if !Public(ip) {
		return nil
	}
	var rec record
	res := d.r.Lookup(ip)
	if !res.Found() {
		return nil
	}
	if err := res.Decode(&rec); err != nil {
		return nil
	}
	out := map[string]any{}
	set := func(k, v string) {
		if v != "" {
			out[k] = v
		}
	}
	set("country", rec.Country.ISOCode)
	if rec.Country.InEU {
		out["isEUCountry"] = "1"
	}
	set("continent", rec.Continent.Code)
	set("city", rec.City.Names["en"])
	if len(rec.Subdivisions) > 0 {
		set("region", rec.Subdivisions[0].Names["en"])
		set("regionCode", rec.Subdivisions[0].ISOCode)
	}
	set("postalCode", rec.Postal.Code)
	if l := rec.Location; l.Latitude != nil && l.Longitude != nil {
		out["latitude"] = strconv.FormatFloat(*l.Latitude, 'f', 5, 64)
		out["longitude"] = strconv.FormatFloat(*l.Longitude, 'f', 5, 64)
	}
	set("timezone", rec.Location.TimeZone)
	if rec.Location.MetroCode != 0 {
		out["metroCode"] = strconv.FormatUint(uint64(rec.Location.MetroCode), 10)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Public reports whether ip can have a location: a global unicast address
// that is not private, shared (100.64.0.0/10: CGNAT and Tailscale's
// addresses) or Tailscale's IPv6 range.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),       // shared address space; Tailscale's IPv4
	netip.MustParsePrefix("fd7a:115c:a1e0::/48"), // Tailscale's IPv6 (also in fc00::/7)
}
