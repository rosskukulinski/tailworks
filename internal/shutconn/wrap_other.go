//go:build !darwin

package shutconn

// wrapListeners: Linux accepts with accept4(SOCK_CLOEXEC), so there is no
// gap, and its conns keep their concrete types (and splice).
const wrapListeners = false
