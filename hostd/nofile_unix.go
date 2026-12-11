//go:build unix

package hostd

import (
	"sync"
	"syscall"
)

var nofileOnce sync.Once

// inheritNofileLimit makes the processes hostd starts (workerd above all)
// inherit the raised open-file limit instead of the soft limit hostd was
// started with.
//
// Go raises its own soft RLIMIT_NOFILE to the hard limit at startup, but
// restores the original soft limit in every child it starts (os/exec and
// syscall.Exec alike), unless the program calls syscall.Setrlimit itself.
// Under launchd the original is 256 (`launchctl limit maxfiles`), and a
// Worker with many SQLite-backed Durable Object classes, each holding its
// database, WAL and SHM files open, plus its sockets, runs out of
// descriptors: workerd logs "Too many open files" and SQLITE_CANTOPEN and
// the request fails with a 500 (#614). Setting the limit to its current,
// already raised, value tells Go to leave it alone in children.
func inheritNofileLimit() {
	nofileOnce.Do(func() {
		var lim syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err == nil {
			_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim)
		}
	})
}
