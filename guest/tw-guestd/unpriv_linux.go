//go:build linux

package main

// workerd runs as an unprivileged user in the guest (issue #893). guestd is
// PID 1 and root: it mounts, sets the clock, brings the network up, reads
// the config drive and holds the control-channel token (GuestConfig.CtlToken).
// workerd needs none of that, so it gets a uid of its own, the app dir and
// the DO dir to go with it, and nothing else: after a V8 escape, tenant
// code is an ordinary user in its own VM. It can't read the config drive
// (root-only once guestd has read it), ptrace guestd or forge its VM's
// control channel. The VM is still what separates it from the host and
// from other tenants; this is the layer behind it.

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// The workerd user. guest/build-image.sh writes the same uid and gid to
// the image's /etc/passwd and /etc/group (TestWorkerdNotRoot pins the
// two together); nothing in the read-only image belongs to it.
const (
	workerdUser = "workerd"
	workerdUID  = 1000
	workerdGID  = 1000
)

// unprivCmd is bin with args, to run as the workerd user: setgroups (to
// none), setgid and setuid between the fork and the exec, which also
// drops every capability root had.
func unprivCmd(bin string, args ...string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: workerdUID, Gid: workerdGID}}
	return cmd
}

// workerdCmd is the guest's workerd with args, as the workerd user, in
// AppDir, with the guest's fixed environment and its output on the console.
func workerdCmd(args ...string) *exec.Cmd {
	cmd := unprivCmd(workerdBin, args...)
	cmd.Dir = proto.AppDir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = []string{"HOME=/tmp", "PATH=/usr/bin:/bin", "TZ=UTC"}
	return cmd
}

// workerdDirs makes the runtime dirs workerd uses, before anything is
// extracted into them: /run/tailworks traversable (workerd's app and DO
// dirs are in it; the rest of it is guestd's) and the DO dir workerd's
// (tmpfs, until a volume is mounted over it).
func workerdDirs() error {
	run := filepath.Dir(proto.AppDir)
	if err := os.MkdirAll(run, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(run, 0o755); err != nil { // MkdirAll leaves an existing dir's mode alone
		return err
	}
	if err := os.MkdirAll(proto.DODir, 0o700); err != nil {
		return err
	}
	return os.Lchown(proto.DODir, workerdUID, workerdGID)
}

// lockConfigDrive makes the config drive root-only once guestd has read
// it: the control-channel token is on it. The kernel made the node
// root-owned (devtmpfs's default; there is no udev in the guest to change
// it) and nothing here changes that, so the mode is what's pinned. guestd
// itself reads the drive again for a rewarm.
func lockConfigDrive(dev string) error {
	return os.Chmod(dev, 0o600)
}

// handToWorkerd makes dir and everything in it workerd's: the app dir,
// whose files root extracted (0600 and 0700) from the config drive or a
// bundle.
func handToWorkerd(dir string) error {
	_, err := chownTree(dir)
	return err
}

// ownDODir makes the DO dir workerd's once its volume is mounted. The
// dir's owner says whether that is still to do: a volume made by mke2fs,
// or last written when workerd ran as root, holds root-owned files and
// gets a one-time pass over them; from then on workerd writes its own.
func ownDODir() error {
	fi, err := os.Stat(proto.DODir)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == workerdUID && st.Gid == workerdGID {
		return nil
	}
	start := time.Now()
	n, err := chownTree(proto.DODir)
	if err != nil {
		return fmt.Errorf("%s: %w", proto.DODir, err)
	}
	if n > 0 {
		logf("DO volume: %d entries handed to %s in %v", n, workerdUser, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// chownTree makes dir and everything in it (symlinks themselves, not
// their targets) the workerd user's, dir itself last: a pass cut short is
// redone next time, not taken as done. n is the number of entries below dir.
func chownTree(dir string) (n int, err error) {
	err = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		n++
		return os.Lchown(p, workerdUID, workerdGID)
	})
	if err != nil {
		return n, err
	}
	return n, os.Lchown(dir, workerdUID, workerdGID)
}
