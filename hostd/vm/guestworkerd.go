//go:build linux || darwin

package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// GuestWorkerd reports the workerd build the guest image carries, from
// its manifest.json (guest/build-image.sh): the npm version and the
// binary's SHA-256. hostd ships a Python app's Pyodide baseline snapshot
// to the guest only when its own workerd is that build
// (ADR-python-snapshots). Empty fields: no manifest, or one that predates
// them.
func (b *Backend) GuestWorkerd() (version, sha256 string, err error) {
	return ImageWorkerd(b.cfg.Rootfs)
}

// ImageWorkerd reads the workerd fields of the manifest next to rootfs.
func ImageWorkerd(rootfs string) (version, sha256 string, err error) {
	bs, err := os.ReadFile(filepath.Join(filepath.Dir(rootfs), "manifest.json"))
	if os.IsNotExist(err) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	var m struct {
		Version string `json:"workerd_version"`
		SHA256  string `json:"workerd_sha256"`
	}
	if err := json.Unmarshal(bs, &m); err != nil {
		return "", "", fmt.Errorf("guest image manifest: %w", err)
	}
	return m.Version, m.SHA256, nil
}
