package shutconn

// wrapListeners: only macOS has the accept/close-on-exec gap.
const wrapListeners = true
