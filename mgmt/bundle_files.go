package mgmt

import (
	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// bundleFiles returns the named files at the root of a tar bundle: the
// entries hostd reads. It checks the tar as hostd's bundle.Unpack does, so
// a bundle hostd refuses (an escaping or absolute path, a symlink or other
// non-regular entry, an oversize bundle, a gzipped one) is an error here
// too, and the deploy is refused with bad_bundle instead of failing on
// every host. A file of that name elsewhere in the tar (app/tailworks.jsonc)
// is not the config: hostd never reads it (#1005). A bundle is a plain tar:
// mgmt no longer gunzips what hosts can't unpack (#1006).
func bundleFiles(b []byte, names ...string) (map[string][]byte, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	return bundle.UnpackSelect(b, func(p string) bool { return want[p] })
}

// standardJSON is how mgmt parses a bundle's tailworks.jsonc and
// wrangler.jsonc/.json: hostd's reader, bundle.StandardJSON, so mgmt refuses
// what hostd refuses. That includes a file over bundle.MaxJSONC or with too
// many '[' and '{' for a config, refused before hujson parses it. hujson
// recurses once per nesting level, and a million '[' overflowed the stack:
// a fatal error that took the whole mgmt process down (#1062). Never hand a
// bundle file to hujson directly. (A function of its own because the
// readers' bundle parameter hides the package.)
func standardJSON(b []byte) ([]byte, error) {
	return bundle.StandardJSON(b)
}
