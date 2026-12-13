//go:build linux

package helper

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Paths under a VM's chroot (#895, security ledger H-vmhelper-path-follow).
// The chroot directory is owned by the jail uid, which is the VMM's: once
// Firecracker runs, whatever the helper finds at a name there may be the
// VMM's doing, a symlink to a root-only file at the name the helper is
// about to open as root, a FIFO that would block it, a directory, a second
// link to another file. The components above the chroot
// (JailBase/firecracker/<id>) are root-owned, so only the final component
// is the VMM's to plant. Every helper-side open of such a path goes
// through here: one path component, opened relative to the chroot with
// O_NOFOLLOW (a symlink is refused, not followed) and O_NONBLOCK (a FIFO
// does not block), then checked on the open fd to be what the helper
// expects: a regular file or a socket the jail uid owns with one link, or
// the block device node the helper itself just made. Owner changes go to
// the fd, never to the path.

// jailName checks that name is one path component.
func jailName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("%q is not one path component", name)
	}
	return nil
}

// openJailEntry opens dir/name itself (O_NOFOLLOW: a symlink is opened as
// a symlink with O_PATH, and refused without it) and stats it. The caller
// checks the type and owner and closes the fd.
func openJailEntry(dir, name string, flags int) (int, *unix.Stat_t, error) {
	if err := jailName(name); err != nil {
		return -1, nil, err
	}
	dfd, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, &os.PathError{Op: "open", Path: dir, Err: err}
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, flags|unix.O_NOFOLLOW|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, &os.PathError{Op: "open", Path: filepath.Join(dir, name), Err: err}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, nil, err
	}
	return fd, &st, nil
}

func jailEntryErr(dir, name, want string, st *unix.Stat_t) error {
	return fmt.Errorf("%s: not %s (mode %#o, uid %d, %d links)", filepath.Join(dir, name), want, st.Mode&unix.S_IFMT, st.Uid, st.Nlink)
}

// openJailFile opens dir/name for reading: a regular file owned by uid with
// one link, never a symlink's target, a FIFO, a directory or a hard link
// to something else. It returns the fd.
func openJailFile(dir, name string, uid int) (int, error) {
	fd, st, err := openJailEntry(dir, name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != uid {
		unix.Close(fd)
		return -1, jailEntryErr(dir, name, fmt.Sprintf("a regular file of uid %d with one link", uid), st)
	}
	// A regular file never blocks; hand it on without O_NONBLOCK.
	if fl, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err == nil {
		unix.FcntlInt(uintptr(fd), unix.F_SETFL, fl&^unix.O_NONBLOCK)
	}
	return fd, nil
}

// claimJailFile checks dir/name, a file the VMM wrote that has been moved
// into a root-only directory, the same way openJailFile does, and makes
// it root's (0600) through the open fd.
func claimJailFile(dir, name string, uid int) error {
	fd, err := openJailFile(dir, name, uid)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Fchown(fd, 0, 0); err != nil {
		return err
	}
	return unix.Fchmod(fd, 0o600)
}

// chownJailNode gives the block device node dir/name, which the helper
// just made (Mknod, so root's) for device rdev, to uid/gid. The node is
// checked on an open fd and the change goes to that fd: a symlink, a
// regular file or another device swapped in at the name meanwhile is
// refused.
func chownJailNode(dir, name string, uid, gid int, rdev uint64) error {
	fd, st, err := openJailEntry(dir, name, unix.O_PATH)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if st.Mode&unix.S_IFMT != unix.S_IFBLK || uint64(st.Rdev) != rdev || st.Uid != 0 {
		return jailEntryErr(dir, name, fmt.Sprintf("root's block device node %d:%d", unix.Major(rdev), unix.Minor(rdev)), st)
	}
	return unix.Fchownat(fd, "", uid, gid, unix.AT_EMPTY_PATH)
}

// dialJailSock connects to the unix socket dir/name: Firecracker's API
// socket, which the VMM binds in its chroot, so the jail uid owns it. The
// socket is pinned and checked first and connected to through
// /proc/self/fd, so a symlink the VMM planted at the name is refused
// rather than connected to as root.
func dialJailSock(ctx context.Context, dir, name string, uid int) (net.Conn, error) {
	fd, st, err := openJailEntry(dir, name, unix.O_PATH)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK || int(st.Uid) != uid {
		return nil, jailEntryErr(dir, name, fmt.Sprintf("a socket of uid %d", uid), st)
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		var oe *net.OpError
		if errors.As(err, &oe) {
			oe.Addr = &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"}
		}
		return nil, err
	}
	return c, nil
}
