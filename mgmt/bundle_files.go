package mgmt

import (
	"bytes"
	"compress/gzip"
	"io"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// bundleFiles returns the named files at the root of a tar or tar.gz
// bundle: the entries hostd reads. It checks the tar as hostd's
// bundle.Unpack does, so a bundle hostd refuses (an escaping or absolute
// path, a symlink or other non-regular entry, an oversize bundle) is an
// error here too, and the deploy is refused with bad_bundle instead of
// failing on every host. A file of that name elsewhere in the tar
// (app/tailworks.jsonc) is not the config: hostd never reads it (#1005).
func bundleFiles(b []byte, names ...string) (map[string][]byte, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var r io.Reader = bytes.NewReader(b)
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return nil, err
		}
		r = gz
	}
	return bundle.UnpackSelect(r, func(p string) bool { return want[p] })
}
