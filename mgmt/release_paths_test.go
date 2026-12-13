package mgmt

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/api"
)

// H-release-artifact-path (audit-2026-12). The version and name of a
// release artifact are path parameters; the generated server binds them
// unescaped and enforces no spec pattern, so the handlers must check them
// before either names a file. A registered host may download artifacts,
// so an unchecked name would let it read any file mgmt can read.

// TestReleaseArtifactPathConfined drives the real router, as a host and as
// an admin, with versions and names that would leave the release
// directory. Each is refused 400 and audited, nothing outside the
// directory is read or written, and the well-formed flow still works.
func TestReleaseArtifactPathConfined(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	canary := []byte("canary " + t.Name() + "\n")
	if err := os.WriteFile(filepath.Join(base, "canary"), canary, 0o600); err != nil {
		t.Fatal(err)
	}
	e := newTestEnvWith(t, func(c *Config) {
		c.Version = "0.2.0"
		c.ReleaseDir = filepath.Join(base, "releases")
	})
	e.asHost("h1").ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "version": "0.2.0"}, nil)

	// raw sends method to path exactly as written (its percent-encoding
	// kept), as the admin or as host h1.
	raw := func(method, path string, body []byte, host bool) (int, string) {
		req, err := http.NewRequest(method, "http://tw-mgmt"+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if got := req.URL.EscapedPath(); got != path {
			t.Fatalf("the client would send %q for %q", got, path)
		}
		req.Header.Set(HostTokenHeader, e.token)
		if host {
			req.Header.Set("Tw-Host-ID", "h1")
		}
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		res, err := e.c.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}

	// The well-formed flow: the admin uploads SHA256SUMS, a host downloads
	// it. The sums also list a name that climbs out of the directory, as a
	// hostile admin's would, so the upload of that name is gated by the
	// name check alone.
	evil := []byte("written outside the release directory\n")
	evilSum := sha256.Sum256(evil)
	sums := "0000000000000000000000000000000000000000000000000000000000000000  tailworks-0.2.0-linux-amd64.tar.gz\n" +
		hex.EncodeToString(evilSum[:]) + "  ../../evil\n"
	if code, out := raw("PUT", "/v1/releases/0.2.0/artifacts/SHA256SUMS", []byte(sums), false); code != 201 {
		t.Fatalf("upload SHA256SUMS: %d %s", code, out)
	}
	if code, out := raw("GET", "/v1/releases/0.2.0/artifacts/SHA256SUMS", nil, true); code != 200 || out != sums {
		t.Fatalf("download SHA256SUMS: %d %q", code, out)
	}

	// The requests below break the spec's patterns on purpose. Since #970
	// the request validator (validate_requests.go) refuses them before the
	// handler, so the hand checks of release_paths.go are a second layer;
	// this test keeps asserting what matters, that nothing leaves the
	// release directory. The suite checks every request against the spec,
	// so tell it; responses are still checked.
	e.expectSpecErr(func(err error) bool {
		return strings.Contains(err.Error(), "/v1/releases/") && strings.Contains(err.Error(), "request: parameter")
	})

	// Versions and names that would leave <ReleaseDir>/0.2.0. Two levels
	// up is base, where the canary is.
	bad := []struct{ ver, name string }{
		{"0.2.0", "..%2F..%2Fcanary"},
		{"0.2.0", "%2e%2e%2f%2e%2e%2fcanary"},
		{"0.2.0", "..%5c..%5ccanary"},
		{"0.2.0", "%2Fetc%2Fpasswd"},
		{"%2e%2e", "canary"},
		{"..%2F0.2.0", "canary"},
		{"0.2.0%2F..", "canary"},
		{"%2e%2e", "SHA256SUMS"},
		{"0.2.0%2F..%2F..%2Fescaped", "SHA256SUMS"},
		{"0.2.0", "..%2F..%2Fevil"},
	}
	for _, tc := range bad {
		path := "/v1/releases/" + tc.ver + "/artifacts/" + tc.name
		code, out := raw("GET", path, nil, true)
		if code != 400 || !strings.Contains(out, `"bad_request"`) || bytes.Contains([]byte(out), canary) {
			t.Errorf("host GET %s: %d %q", path, code, out)
		}
		if code, out = raw("PUT", path, evil, false); code != 400 || !strings.Contains(out, `"bad_request"`) {
			t.Errorf("admin PUT %s: %d %q", path, code, out)
		}
	}
	if d := e.m.releaseDir(".."); d != "" {
		t.Errorf("releaseDir(..) = %q", d)
	}
	if s := e.m.artifactSum("..", "SHA256SUMS"); s != "" {
		t.Errorf("artifactSum(..) = %q", s)
	}

	// Nothing was written outside the release's directory, and no upload
	// was left behind: base holds the canary and the one SHA256SUMS.
	var files []string
	if err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(base, p)
			files = append(files, rel)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"canary", filepath.Join("releases", "0.2.0", "SHA256SUMS")}; strings.Join(files, ",") != strings.Join(want, ",") {
		t.Errorf("files under base: %q, want %q", files, want)
	}

	// The validator answered, not the handler: no request reached the
	// release_paths.go checks, so none is in the audit trail as a
	// release_artifact_path deny (those record a request the validator
	// let through, which the spec's patterns make impossible).
	var audit struct {
		Items []AuditRecord `json:"items"`
	}
	e.c.ok("GET", "/v1/audit?kind=deny", nil, &audit)
	for _, rec := range audit.Items {
		if rec.Kind == "deny" && rec.Code == "release_artifact_path" {
			t.Errorf("a release_artifact_path deny record: the handler saw a request the validator should have refused: %+v", rec)
		}
	}
}

// TestReleaseArtifactPatterns is the table for the two patterns, and pins
// them to the spec's: a change in api/openapi.yaml must land here too.
func TestReleaseArtifactPatterns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ver, name string
		ok        bool
	}{
		{"0.2.0", "SHA256SUMS", true},
		{"10.0.123", "tailworks-10.0.123-linux-amd64.tar.gz", true},
		{"0.2.0", "tailworks-0.2.0-darwin-arm64.tar.gz", true},
		{"0.2.0", "tailworks-0.3.0-linux-arm64.tar.gz", true}, // the name's version is not checked against the path's
		{"v0.2.0", "SHA256SUMS", false},
		{"0.2", "SHA256SUMS", false},
		{"0.2.0-rc.1", "SHA256SUMS", false},
		{"0.2.0 ", "SHA256SUMS", false},
		{"..", "SHA256SUMS", false},
		{"0.2.0/..", "SHA256SUMS", false},
		{"", "SHA256SUMS", false},
		{"0.2.0", "", false},
		{"0.2.0", "sha256sums", false},
		{"0.2.0", "SHA256SUMS.sig", false},
		{"0.2.0", "../SHA256SUMS", false},
		{"0.2.0", "SHA256SUMS/..", false},
		{"0.2.0", "tailworks-0.2.0-windows-amd64.tar.gz", false},
		{"0.2.0", "tailworks-0.2.0-linux-amd64.tar.gz\n", false},
		{"0.2.0", ".upload-0123456789abcdef", false},
	} {
		err := checkReleaseArtifact(tc.ver, tc.name)
		if (err == nil) != tc.ok {
			t.Errorf("checkReleaseArtifact(%q, %q) = %v, want ok=%v", tc.ver, tc.name, err, tc.ok)
		}
	}
	spec := string(api.OpenAPI)
	for _, re := range []*regexp.Regexp{releaseVersionRE, releaseArtifactNameRE} {
		if !strings.Contains(spec, "pattern: "+strconv.Quote(re.String())) {
			t.Errorf("api/openapi.yaml has no pattern %s", strconv.Quote(re.String()))
		}
	}
}
