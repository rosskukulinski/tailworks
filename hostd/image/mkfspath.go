package image

import (
	"errors"
	"os"
	"os/exec"
)

// mkfsErofsFallbacks are where Homebrew puts mkfs.erofs (brew install
// erofs-utils) when it isn't on PATH: tw up --service's LaunchAgent runs
// tw-hostd with PATH <tw's bin>:/usr/local/bin:/usr/bin:/bin, which has
// Intel Homebrew's /usr/local/bin but not Apple silicon's /opt/homebrew/bin
// (issue #760).
var mkfsErofsFallbacks = []string{"/opt/homebrew/bin/mkfs.erofs"}

// lookMkfsErofs finds mkfs.erofs: PATH, then mkfsErofsFallbacks.
func lookMkfsErofs() (string, error) {
	if p, err := exec.LookPath("mkfs.erofs"); err == nil {
		return p, nil
	}
	for _, p := range mkfsErofsFallbacks {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", errors.New("mkfs.erofs not found (install erofs-utils)")
}
