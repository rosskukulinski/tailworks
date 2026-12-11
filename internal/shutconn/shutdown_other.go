//go:build !unix

package shutconn

import "net"

func shutdown(net.Conn) {}
