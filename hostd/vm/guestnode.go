//go:build linux || darwin

package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// GuestNode reports the Node.js version the guest image carries (its
// manifest.json "nodejs", guest/build-image.sh; issue #972): "" for an
// image built without it, which can't run runtime "node" apps.
func (b *Backend) GuestNode() (string, error) {
	return ImageNode(b.cfg.Rootfs)
}

// ImageNode reads the Node.js version from the manifest next to rootfs
// ("" without a manifest, or one that predates Node in the guest).
func ImageNode(rootfs string) (string, error) {
	bs, err := os.ReadFile(filepath.Join(filepath.Dir(rootfs), "manifest.json"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var m struct {
		NodeJS struct {
			Version string `json:"version"`
		} `json:"nodejs"`
	}
	if err := json.Unmarshal(bs, &m); err != nil {
		return "", fmt.Errorf("guest image manifest: %w", err)
	}
	return m.NodeJS.Version, nil
}
