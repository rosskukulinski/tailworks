package releasesig

import "os/exec"

// HaveSSHKeygen reports whether ssh-keygen (OpenSSH) is on PATH. A
// release's install.sh checks SHA256SUMS.sig with it and refuses a signed
// release it can't check (issue #885), so a caller that has already
// verified the release with VerifyTree passes --allow-unsigned to
// install.sh when ssh-keygen is missing.
func HaveSSHKeygen() bool {
	_, err := exec.LookPath("ssh-keygen")
	return err == nil
}
