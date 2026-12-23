package hostdrun

import (
	"fmt"
	"log/slog"
	"net/netip"
	"sync"

	"github.com/rosskukulinski/tailworks/internal/geoip"
)

// openGeoIP resolves tw-hostd -geoip-db (ADR-geoip) into
// hostd.Config.GeoIP, the request.cf geolocation of public requests. ""
// or "off" (the default): none, and the geo fields stay absent. A path:
// that operator-supplied MaxMind DB file, which must open, or tw-hostd
// doesn't start. tailworks ships no database.
//
// A database is opened once per process and stays mapped (tests may start
// more than one runtime).
func openGeoIP(path string, log *slog.Logger) (func(netip.Addr) map[string]any, error) {
	if path == "" || path == "off" {
		return nil, nil
	}
	db, err := geoipOpenOnce(path)
	if err != nil {
		return nil, fmt.Errorf("-geoip-db %s: %w", path, err)
	}
	log.Info("geoip: public requests get request.cf geolocation", "db", path, "type", db.Type, "built", db.When.Format("2006-01-02"))
	return db.CF, nil
}

var geoipDBs struct {
	sync.Mutex
	m map[string]*geoip.DB
}

func geoipOpenOnce(path string) (*geoip.DB, error) {
	geoipDBs.Lock()
	defer geoipDBs.Unlock()
	if db := geoipDBs.m[path]; db != nil {
		return db, nil
	}
	db, err := geoip.Open(path)
	if err != nil {
		return nil, err
	}
	if geoipDBs.m == nil {
		geoipDBs.m = map[string]*geoip.DB{}
	}
	geoipDBs.m[path] = db
	return db, nil
}
