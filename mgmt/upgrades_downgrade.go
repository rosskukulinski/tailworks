package mgmt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"github.com/rosskukulinski/tailworks/internal/version"
)

// Fleet downgrades (issue #886; audit finding security-dataplane SD-04).
//
// An upgrade run moves hosts up to its target: a host at or past the target
// is skipped, and tw-hostd refuses an order for a release older than the
// one it runs (hostd/upgrade_downgrade.go), so a wrong or compromised mgmt
// can't roll a host back to a release with a known bug. The operator asks
// for a downgrade explicitly: `tw upgrade fleet <version> --downgrade`
// (UpgradeRequest.Downgrade). Such a run plans a step for every host that
// doesn't run the target, newer ones included, and marks each push order
// `downgrade: true`, the only thing that lets a host install an older
// release. A run without the flag never sends that mark.
//
// mgmt itself is never downgraded by a run: the target may not be older
// than the planning replica (PlanUpgrade's blocker), so a fleet rollback is
// `tw upgrade rollback` on mgmt's machine (or the operator's deployment
// system) first, then `tw upgrade fleet <that version> --downgrade` for the
// hosts.

// hostAtTarget reports whether a host that reports version v has reached a
// run's target tv: at least tv for an upgrade; exactly tv for a downgrade
// run, whose hosts start above it. A dev build has reached every target.
func hostAtTarget(v string, tv version.Semver, downgrade bool) bool {
	if !downgrade {
		return atLeast(v, tv)
	}
	if v == version.Dev {
		return true
	}
	if v == "" {
		v = version.Legacy
	}
	sv, err := version.Parse(v)
	return err == nil && sv.Compare(tv) == 0
}

// skippedHostDetail says why a host step is skipped: the host runs the
// target already, or a newer release that only a downgrade run replaces.
func skippedHostDetail(v string, tv version.Semver, downgrade bool) string {
	if sv, err := version.Parse(v); err == nil && sv.Compare(tv) > 0 && !downgrade {
		return fmt.Sprintf("runs %s, newer than %s: skipped (tw upgrade fleet %s --downgrade would install it)", v, tv, tv)
	}
	return "already runs " + v
}

// downgradeNote is appended to a host step's detail when the step installs
// an older release than the host runs ("" otherwise).
func downgradeNote(v string, tv version.Semver, downgrade bool) string {
	if sv, err := version.Parse(v); downgrade && err == nil && sv.Compare(tv) > 0 {
		return " (a downgrade from " + v + ")"
	}
	return ""
}

// errDowngradeRefused is hostd's code for an order it refuses because the
// release is older than the one it runs and the order is not marked as a
// downgrade (hostd.ErrDowngradeRefused; docs/errors.md#downgrade_refused).
const errDowngradeRefused = "downgrade_refused"

// pushError is a non-2xx answer to a push (pushJSON): the status, and the
// code and message of the host's error body when it sent one (hostd's
// writeAPIError), so a run can tell a refusal from a transport failure.
type pushError struct {
	Path       string
	StatusCode int
	Status     string // "409 Conflict"
	Code       string
	Message    string
}

func (e *pushError) Error() string {
	s := "push " + e.Path + ": " + e.Status
	if e.Code != "" {
		s += ": " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

var errorCodeRE = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// newPushError reads the host's error body (bounded). Its text ends up in
// the run's reason and the audit trail, so it is clipped and made
// printable here; cmd/tw renders it through termsafe as well.
func newPushError(path string, resp *http.Response) error {
	e := &pushError{Path: path, StatusCode: resp.StatusCode, Status: resp.Status}
	var body struct{ Code, Message string }
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil {
		if errorCodeRE.MatchString(body.Code) {
			e.Code = body.Code
		}
		e.Message = printable(body.Message, 300)
	}
	return e
}

// printable clips s to max runes and replaces every rune that doesn't print
// (control characters included) with '?'.
func printable(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == max {
			b.WriteString("…")
			break
		}
		if !unicode.IsPrint(r) {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// downgradeRefused is err as the host's downgrade refusal, or nil. The run
// pauses on it at once: the host's answer doesn't change with a retry, and
// the operator has to decide (tw upgrade fleet <version> --downgrade, or
// abort).
func downgradeRefused(err error) *pushError {
	var pe *pushError
	if errors.As(err, &pe) && pe.Code == errDowngradeRefused {
		return pe
	}
	return nil
}
