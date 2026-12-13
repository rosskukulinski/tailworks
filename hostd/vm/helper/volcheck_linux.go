//go:build linux

package helper

import (
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// checkVolume is the request-only part of a volume's validation: a 32-byte
// key and a non-empty name of at most 256 bytes without NUL or newline. It
// needs no fd and no state, so start runs it with its other field checks,
// before any slot, netns, chroot or listener exists (security/LOOP.md I8);
// volumes.attach runs it too, for the attach-later path.
func checkVolume(v *helperapi.Volume) error {
	if len(v.Key) != 32 {
		return herr(helperapi.CodeBadRequest, "volume key must be 32 bytes")
	}
	if v.Name == "" || strings.ContainsAny(v.Name, "\n\x00") || len(v.Name) > 256 {
		return herr(helperapi.CodeBadRequest, "bad volume name")
	}
	return nil
}
