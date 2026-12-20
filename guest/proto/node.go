package proto

// A Node guest (tailworks.jsonc "runtime": "node" with "tier": "microvm";
// ADR-062 as amended 2026-12-19, issue #972): guestd runs the app with
// the image's Node.js (NodeBin) instead of workerd, as the unprivileged
// workerd user, in AppDir.
//
//	host netd ─▶ hostd (signs x-tw-caller) ─▶ gateway ─▶ guest:IngressPort ─▶ node
//	node fetch()/http ─▶ HTTP(S)_PROXY = gateway:EgressNode ─▶ hostd's egress proxy ─▶ netd
//
// The caller-signing key and the proxy credential are made by hostd for
// each boot and reach the app in Env; nothing tailnet-related does. The
// gateway listens on EgressNode only, so every other connection the app
// opens is reset: its egress is enforced, not cooperative.

// NodeBin is the Node.js the guest image ships (guest/build-image.sh).
const NodeBin = "/usr/bin/node"

// EgressNode is the gateway port of a Node guest's HTTP(S) proxy: hostd's
// per-boot egress proxy (Basic auth), the same handler a process-tier
// Node app reaches on loopback.
const EgressNode = 3131

// NodeConfig is what guestd needs to run a Node app.
type NodeConfig struct {
	// Argv is node's argv after the binary: the app's own node.args and its
	// main module (relative to AppDir).
	Argv []string `json:"argv"`
	// Env is the app's whole environment (KEY=VALUE): PORT is IngressPort,
	// HTTP(S)_PROXY the gateway's EgressNode, TW_CALLER_KEY the boot's key.
	Env []string `json:"env"`
	// Health is the path guestd GETs on 127.0.0.1:IngressPort until the app
	// answers (any HTTP status counts), then it reports "ready".
	Health string `json:"health"`
	// HeapPercent, if > 0, caps the V8 heap at that share of the guest's
	// RAM (--max-old-space-size, prepended to Argv). 0: the app sets its
	// own cap (node.args or NODE_OPTIONS), or none.
	HeapPercent int `json:"heapPercent,omitempty"`
}
