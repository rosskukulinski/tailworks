//go:build unix

package shutconn

import (
	"net"
	"syscall"
)

// shutdown shuts c's socket down in both directions. It's a no-op for a
// conn without a file descriptor (tsnet, net.Pipe) or one already closed.
func shutdown(c net.Conn) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return
	}
	rc.Control(func(fd uintptr) { syscall.Shutdown(int(fd), syscall.SHUT_RDWR) })
}
