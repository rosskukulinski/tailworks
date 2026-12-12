//go:build !linux

package main

import (
	"os"
	"syscall"
)

// upgradeSyncFS flushes every file system: there is no syncfs here.
func upgradeSyncFS(*os.File) error {
	syscall.Sync()
	return nil
}
