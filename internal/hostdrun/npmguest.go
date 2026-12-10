package hostdrun

import (
	"log/slog"

	"github.com/rosskukulinski/tailworks/internal/npminstall"
)

// logNPMGuest says, at startup, why an npm install's guest package
// (@tailworks/vm-<os>-<arch>, issue #759) isn't used: it is another
// version than this tw-hostd. VMAsset then skips it; tw doctor gives the
// same reason and the npm command that fixes it.
func logNPMGuest(log *slog.Logger) {
	in, ok := npminstall.Self()
	if !ok {
		return
	}
	if _, found, err := npminstall.VMDir(in); err != nil {
		log.Warn("microVM guest package not used", "reason", err)
	} else if !found {
		log.Info("npm install without the microVM guest package: process tier only", "fix", in.VMInstallCommand())
	}
}
