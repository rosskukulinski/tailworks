package hostdrun

import (
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sync"

	"github.com/rosskukulinski/tailworks/internal/geoip"
)

// openGeoIP resolves tw-hostd -geoip-db (ADR-geoip) into
// hostd.Config.GeoIP, the request.cf geolocation of public requests:
//
//   - "off": none;
//   - "": the release's share/tailworks/geoip/dbip-city-lite.mmdb beside
//     this executable's bin/ (an install.sh prefix or an npm platform
//     package). Without one (a source build) public requests get no geo
//     fields, as tailnet requests never do; that is logged, not an error;
//   - a path: that file, which must open.
//
// A database is opened once per process and stays mapped (tw up and
// tests may start more than one runtime).
func openGeoIP(flagVal string, log *slog.Logger) (func(netip.Addr) map[string]any, error) {
	path := flagVal
	switch flagVal {
	case "off":
		log.Info("geoip: off (-geoip-db off): public requests get no request.cf geolocation")
		return nil, nil
	case "":
		path = geoipReleasePath()
		if path == "" {
			log.Info("geoip: no database in this install (share/tailworks/geoip/" + geoip.FileName + "): public requests get no request.cf geolocation")
			return nil, nil
		}
	}
	db, err := geoipOpenOnce(path)
	if err != nil {
		return nil, fmt.Errorf("-geoip-db %s: %w", path, err)
	}
	log.Info("geoip: public requests get request.cf geolocation", "db", path, "type", db.Type, "built", db.When.Format("2006-01-02"), "credit", geoip.Attribution)
	return db.CF, nil
}

// geoipReleasePath is <prefix>/share/tailworks/geoip/dbip-city-lite.mmdb
// for the running executable's <prefix>/bin, or "" if there is none.
func geoipReleasePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	p := filepath.Join(filepath.Dir(filepath.Dir(exe)), "share", "tailworks", "geoip", geoip.FileName)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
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
