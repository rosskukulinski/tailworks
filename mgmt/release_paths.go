package mgmt

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"regexp"
)

// Release artifacts live at <ReleaseDir>/<version>/<name>, and both
// components arrive as path parameters of
// /v1/releases/{version}/artifacts/{name}. The spec gives each a pattern,
// but no spec pattern is enforced at runtime: the generated server binds
// the unescaped path values and calls the handler. So the handlers check
// them here, before either names a file. A value that matches is one path
// segment with no separator in it, so the file it names is inside the
// release's directory; the os.Root the handlers then open through is the
// second line, in case a pattern is ever loosened.
//
// The patterns are the spec's, byte for byte
// (TestReleaseArtifactPatternsMatchSpec), and the name pattern is also
// hostd's (hostd/upgrade.go artifactNameRE).
var (
	releaseVersionRE      = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	releaseArtifactNameRE = regexp.MustCompile(`^(SHA256SUMS|tailworks-[0-9]+\.[0-9]+\.[0-9]+-(darwin|linux)-(amd64|arm64)\.tar\.gz)$`)
)

// checkReleaseArtifact is the 400 for a release version or artifact name
// of a shape the spec doesn't allow, nil when both are well-formed.
func checkReleaseArtifact(ver, name string) error {
	if !releaseVersionRE.MatchString(ver) {
		return errf(400, "bad_request", "invalid release version %q: want MAJOR.MINOR.PATCH", clipParam(ver))
	}
	if !releaseArtifactNameRE.MatchString(name) {
		return errf(400, "bad_request", "invalid artifact name %q: want SHA256SUMS or tailworks-<version>-<os>-<arch>.tar.gz", clipParam(name))
	}
	return nil
}

// releaseArtifactOK checks the version and name of an artifact request.
// A malformed one is answered 400 and audited as a deny, so a probe shows
// in `tw audit` with the principal that sent it; false means the response
// has been written.
func (a *v1api) releaseArtifactOK(w http.ResponseWriter, r *http.Request, ver, name string) bool {
	err := checkReleaseArtifact(ver, name)
	if err == nil {
		return true
	}
	a.s.M.audit(r.Context(), AuditRecord{Kind: "deny", Code: "release_artifact_path", ActingFor: principalOf(r.Context()).Actor(r)},
		map[string]any{"version": clipParam(ver), "name": clipParam(name)})
	writeErr(w, r, err)
	return false
}

// clipParam bounds a request value that is echoed in an error or an audit
// record.
func clipParam(s string) string {
	const max = 96
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// createTempIn opens a new ".upload-<random>" file inside root (0600,
// O_EXCL) and returns it with its name relative to root. artifactNames
// skips dot-files, so a half-written upload is never listed.
func createTempIn(root *os.Root) (*os.File, string, error) {
	for range 100 {
		var b [8]byte
		rand.Read(b[:])
		name := ".upload-" + hex.EncodeToString(b[:])
		f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, name, err
	}
	return nil, "", errors.New("release upload: could not create a temporary file")
}
