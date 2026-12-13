package helperapi

import (
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
)

// maxRights is the most descriptors one packet may carry (a start sends
// five, an attach one); the control buffer has room for exactly that many.
const maxRights = 16

// readPacket reads one packet from c into buf and returns its length and
// the descriptors that travelled with it as SCM_RIGHTS, all close-on-exec.
// Both sides of the helper socket read only through here.
//
// The kernel installs a packet's descriptors in this process before the
// read returns, and does so for an empty packet too, which ReadMsgUnix
// reports as io.EOF with n == 0 (issue #1021). So the rights are parsed
// whatever the read returned, and on any error they are closed here: an
// error leaves nothing open, and a caller owns descriptors only with a
// packet. An empty packet that carries descriptors is refused as
// malformed rather than read as the peer hanging up: Go's writers never
// send one (WriteMsgUnix puts a byte into an otherwise empty packet), but
// any process with the caller's uid can with sendmsg(2). A packet larger
// than buf (MSG_TRUNC) is refused the same way: the rest of it is gone,
// so it could never be parsed, and its descriptors are closed.
func readPacket(c *net.UnixConn, buf []byte) (int, []int, error) {
	oob := make([]byte, syscall.CmsgSpace(maxRights*4))
	n, oobn, flags, _, err := c.ReadMsgUnix(buf, oob)
	fds := ParseRights(oob[:oobn])
	if err == nil && n > 0 && flags&syscall.MSG_TRUNC == 0 {
		return n, fds, nil
	}
	closeFDs(fds)
	switch {
	case err == nil && flags&syscall.MSG_TRUNC != 0:
		return 0, nil, fmt.Errorf("bad request: packet larger than %d bytes", len(buf))
	case len(fds) > 0 && (err == nil || errors.Is(err, io.EOF)):
		return 0, nil, fmt.Errorf("bad packet: empty, with %d descriptors", len(fds))
	case err == nil:
		return 0, nil, io.EOF
	}
	return 0, nil, err
}
