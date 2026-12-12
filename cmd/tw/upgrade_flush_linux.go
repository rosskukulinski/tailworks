package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// upgradeSyncFS writes back the file system holding f and waits for it.
func upgradeSyncFS(f *os.File) error {
	return unix.Syncfs(int(f.Fd()))
}
