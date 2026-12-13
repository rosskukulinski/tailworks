package hostd

import (
	"fmt"

	"github.com/rosskukulinski/tailworks/internal/version"
)

// Downgrade guard (issue #886; audit finding security-dataplane SD-04).
//
// The release signature says a tarball is genuine, and installArtifact
// checks it is the version that was ordered, but neither says the order
// moves this host forward: a tw-mgmt that is wrong, or compromised (threat
// model B10), could order a signed older release with a known bug. So the
// host compares the ordered version with the one it runs and refuses to
// go back unless the order says that is the intent (UpgradeOrder.Downgrade),
// which mgmt sets only for a run the operator started with
// `tw upgrade fleet <version> --downgrade`. `tw upgrade` and get.sh refuse a
// downgrade the same way; `tw upgrade rollback` is the explicit way back on
// a tw up machine.
//
// The comparison is internal/version's: MAJOR.MINOR.PATCH, with a suffix
// ("0.7.1-1a2b3c4d-dirty", "0.7.1-dev") ignored, as every other version
// check in tailworks does. A running version that is not a version at all
// ("dev", an unstamped `go build`) never refuses: there is nothing to
// compare it with, and a developer build is never refused, as in the skew
// checks (ADR-041 §7). The ordered version is always MAJOR.MINOR.PATCH
// (artifactNameRE), and a version equal to the running one is not a
// downgrade.

// ErrDowngradeRefused is the error code of a refused downgrade order
// (docs/errors.md#downgrade_refused).
const ErrDowngradeRefused = "downgrade_refused"

// downgradeRefusal is why the order o may not run on a host running the
// version `running`, or nil when it may.
func downgradeRefusal(running string, o UpgradeOrder) *apiError {
	cur, err := version.Parse(running)
	if err != nil {
		return nil // "dev", or no version at all: nothing to compare
	}
	want, err := version.Parse(o.Version)
	if err != nil || want.Compare(cur) >= 0 || o.Downgrade {
		return nil
	}
	return &apiError{Code: ErrDowngradeRefused, Detail: fmt.Sprintf(
		"this host runs tw %s and %s is older; the order is not marked as a downgrade (a fleet rollback is tw upgrade fleet %s --downgrade)",
		running, o.Version, o.Version)}
}
