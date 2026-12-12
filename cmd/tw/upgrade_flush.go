package main

import "os"

// Flushing tw upgrade's writes before the new release starts (#827).
//
// An upgrade writes several hundred MB just before it starts the new
// release: the extracted release in <state>/upgrade, install.sh's copy of
// it into the prefix, and the backup. Left to the kernel's writeback, that
// goes to disk while the new tw-mgmt starts. On a slow disk (a loaded CI
// runner, an SD card) mgmt's SQLite commits then wait in fsync behind it,
// and as mgmt's store has a single connection, every request waits behind
// those commits: mgmt answered nothing for the whole 20 s health window,
// so the gate saw only timeouts instead of the version it was checking.
//
// So tw upgrade deletes the extracted release once install.sh has run
// (deleted files need no writeback) and flushes the file systems that hold
// the prefix and the state dir before it starts tw again. The wait moves
// out of the health window, and the backup and the new binaries are on
// disk before anything depends on them.

// upgradeFlush flushes the file systems holding each dir (Linux: syncfs;
// elsewhere: sync). It is a precaution: an error is only reported.
func upgradeFlush(dirs ...string) error {
	var first error
	for _, d := range dirs {
		if d == "" {
			continue
		}
		f, err := os.Open(d)
		if err != nil {
			if first == nil && !os.IsNotExist(err) {
				first = err
			}
			continue
		}
		err = upgradeSyncFS(f) // upgrade_flush_linux.go, upgrade_flush_other.go
		f.Close()
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
