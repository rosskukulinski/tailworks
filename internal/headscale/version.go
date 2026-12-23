package headscale

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/tsapi"
	"golang.org/x/mod/semver"
)

// CheckVersion reports ErrTooOld (wrapped with the reason) for a server
// older than MinVersion. It probes POST /api/v1/policy/check, which
// releases before v0.29 lack, then reads the release from GET /version
// (served on the same listener as the API, as {"version":"v0.29.9",…}).
//
// A server that has the policy check but reports no version CheckVersion
// can compare (a 404 for /version, or a dev build reporting "dev") is
// accepted: it is v0.29 or later, and only the release refusal for #738
// depends on the patch level.
func (c *Client) CheckVersion(ctx context.Context) error {
	err := c.ValidatePolicy(ctx, []byte("{}"))
	if errors.Is(err, ErrTooOld) || tsapi.IsUnauthorized(err) {
		return err
	}
	// A 400 for "{}" is still a server that has the endpoint.
	var out struct {
		Version string `json:"version"`
	}
	if err := c.do(ctx, "GET", "/version", nil, &out); err != nil {
		return nil
	}
	if headscaleVersionTooOld(out.Version) {
		return fmt.Errorf("%w: the server reports %s, and Headscale v0.29.7 and earlier drop traffic between Tailscale clients of different minor versions (a 1.104 client can't reach tailworks' nodes; fixed in v0.29.8)", ErrTooOld, out.Version)
	}
	return nil
}

// headscaleGitDescribe matches the pre-release part git describe adds to a
// build past a tag (v0.29.8-5-gabc1234[-dirty]): such a build contains
// that release, so it compares as the release itself.
var headscaleGitDescribe = regexp.MustCompile(`^-[0-9]+-g[0-9a-f]+(-dirty)?$`)

// headscaleVersionTooOld reports whether a version string Headscale
// reports is a release older than MinVersion. Strings that aren't semver
// ("dev", "") are not known to be too old. A missing "v" is tolerated; a
// pre-release of a version (v0.29.8-beta.1) is older than that version.
func headscaleVersionTooOld(v string) bool {
	v = strings.TrimSpace(v)
	if v != "" && v[0] != 'v' {
		v = "v" + v
	}
	if !semver.IsValid(v) {
		return false
	}
	v = semver.Canonical(v)
	if pre := semver.Prerelease(v); headscaleGitDescribe.MatchString(pre) {
		v = strings.TrimSuffix(v, pre)
	}
	return semver.Compare(v, MinVersion) < 0
}
