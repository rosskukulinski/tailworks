package hostd

// runtime "node" in the microVM tier (ADR-062 as amended 2026-12-19,
// issue #972). The app runs on the guest image's Node.js, supervised by
// tw-guestd (guest/tw-guestd/node_linux.go), and everything else is the
// process tier's, on the host:
//
//	caller ─WG─▶ workload node (netd) ─▶ hostd nodeIngress: signs x-tw-caller
//	       ─▶ gateway ─▶ guest:proto.IngressPort ─▶ app
//	app fetch()/http ─▶ HTTP(S)_PROXY = gateway:proto.EgressNode
//	       ─▶ hostd nodeEgress (Basic auth) ─▶ netd egress (workload node, ADR-019)
//
// The caller-signing key and the proxy credential are fresh for every
// boot of the VM (bootSpec) and reach the app in its environment. The
// gateway listens on EgressNode only: every other connection from the
// guest is reset (vnet.go), so egress through the proxy is enforced, not
// cooperative, on every microVM host. The V8 heap is capped at
// nodeVMHeapPercent of the guest's RAM (the host-wide VM size; there is no
// per-workload memory setting yet). TW_DATA_DIR is the workload's
// persistent encrypted volume, as for a workerd guest's DO storage.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/sandbox"
)

// nodeVMHeapPercent is the V8 heap cap of a Node guest, as a share of
// the guest's RAM (the rest is Node's own, native modules', buffers', the
// guest kernel's and tmpfs's).
const nodeVMHeapPercent = 60

// nodeVMHealthWait bounds the wait for a booted Node guest's app to
// answer through hostd (the guest already saw it answer).
const nodeVMHealthWait = 30 * time.Second

// startNodeVMInstance writes the app into a fresh instance dir (the guest's
// config drive), boots its microVM and waits for the app to answer.
func (h *Host) startNodeVMInstance(w *workload, depID string, app *bundle.App, n int) (*instance, error) {
	if app.Node.Listen == "unix" {
		return nil, &apiError{Code: "bad_bundle", Detail: bundle.ErrNodeUnixMicroVM}
	}
	if g, ok := h.cfg.VM.(guestNoder); ok {
		// A guest image from before Node was in it (a mixed install) would
		// boot without the app and time out; say why instead.
		if v, err := g.GuestNode(); err == nil && v == "" {
			return nil, fmt.Errorf("runtime \"node\" in the microvm tier: this host's guest image has no Node.js (its manifest.json has no \"nodejs\"); install a release whose guest has it, or deploy with \"tier\": \"process\"")
		}
	}
	dir := h.instanceDir(n)
	if err := writeNodeFiles(dir, app.Node.Files); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	np := &nodeProc{listen: "tcp", port: proto.IngressPort, addr: fmt.Sprintf("%s:%d", proto.GuestIP, proto.IngressPort),
		dataDir: proto.DODir}
	inst := &instance{h: h, w: w, depID: depID, dir: dir, app: app, tier: bundle.TierMicroVM, node: np,
		phases: map[string]int64{}}
	vol, err := h.nodeVMVolume(w, inst)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		vm := inst.currentVM()
		if vm == nil {
			return nil, errors.New("microVM is not running")
		}
		return vm.DialGuest(ctx)
	}
	tr := nodeTransport(dial)                                                          // upstream_headers.go (#1115)
	inst.direct = &http.Client{Timeout: 10 * time.Second, Transport: boundHeaders(tr)} // instadmin.go (#1107)
	inst.ingress = h.nodeIngress(inst, tr)                                             // node.go: signs x-tw-caller
	heap := nodeVMHeapPercent
	if len(nodeHeapArgs(app.Node.Args, nodeEnv(app), 1)) == len(app.Node.Args) {
		heap = 0 // the app sets its own cap (limits.go)
	}
	inst.spec = sandbox.Spec{
		ID:     fmt.Sprintf("i%d", n),
		AppDir: dir,
		Debug:  h.cfg.VMDebug,
		Volume: vol,
		Log:    h.log.With("workload", w.name),
		// The guest reaches its egress proxy and nothing else (vnet.go).
		Handlers: map[uint16]http.Handler{proto.EgressNode: h.nodeEgress(inst)},
		Node: &proto.NodeConfig{
			Argv:        append(append([]string{}, app.Node.Args...), app.Node.Main),
			Health:      app.Node.Health,
			HeapPercent: heap,
		},
	}
	t := time.Now()
	if err := inst.spawn(); err != nil {
		inst.stop()
		return nil, err
	}
	inst.phases["spawn"] = time.Since(t).Milliseconds()
	t = time.Now()
	if err := inst.waitNodeVMHealthy(nodeVMHealthWait); err != nil {
		inst.stop()
		return nil, err
	}
	inst.phases["health"] = time.Since(t).Milliseconds()
	inst.ready.Store(true) // from now on a VM crash restarts forever (restart.go)
	return inst, nil
}

// guestNoder is a microVM backend that knows its guest image's Node.js
// (hostd/vm Backend.GuestNode).
type guestNoder interface {
	GuestNode() (string, error)
}

// writeNodeFiles writes a Node app's bundle files into dir.
func writeNodeFiles(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for p, b := range files {
		fp := filepath.Join(dir, filepath.FromSlash(p))
		if !strings.HasPrefix(fp, dir+string(filepath.Separator)) {
			return fmt.Errorf("bundle: unsafe path %q", p)
		}
		if err := os.MkdirAll(filepath.Dir(fp), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(fp, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// nodeVMVolume is the workload's persistent, encrypted volume (TW_DATA_DIR
// in the guest). Its key comes from mgmt custody, released only to the
// namespace lease holder at this epoch, as for a workerd guest's DO
// storage (workload.go startInstance).
func (h *Host) nodeVMVolume(w *workload, inst *instance) (*sandbox.Volume, error) {
	w.mu.Lock()
	epoch := w.epoch
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	t := time.Now()
	key, err := h.mgmt.VolumeKey(ctx, w.tenantID, w.name, epoch)
	inst.phases["volume_key"] = time.Since(t).Milliseconds()
	if err != nil {
		return nil, fmt.Errorf("data volume key: %w", err)
	}
	vol := &sandbox.Volume{Path: h.volumePath(w), Name: w.tenantID + "/" + w.name, Epoch: epoch, Key: key, SizeMiB: h.cfg.VMVolumeMiB}
	inst.doStorage = "volume:" + vol.Path
	return vol, nil
}

// bootSpec is the spec bootVM boots: inst.spec, and for a Node guest with
// this boot's fresh caller key and proxy credential in the app's
// environment (the previous boot's stop working at once).
func (inst *instance) bootSpec() sandbox.Spec {
	np := inst.node
	if np == nil || inst.spec.Node == nil {
		return inst.spec
	}
	key := make([]byte, 32)
	rand.Read(key)
	token := randB64(24)
	s := inst.spec
	nc := *s.Node
	nc.Env = nodeVMEnv(inst, key, token)
	s.Node = &nc
	np.mu.Lock()
	np.key, np.token, np.started = key, token, time.Now()
	np.starts++
	np.mu.Unlock()
	return s
}

// nodeVMEnv is a Node guest app's environment: what the process tier
// sets (node.go spawnNode), with the guest's addresses, then node.env and
// deploy vars where they don't collide with it.
func nodeVMEnv(inst *instance, key []byte, token string) []string {
	gw := net.JoinHostPort(proto.GatewayIP, strconv.Itoa(proto.EgressNode))
	proxy := (&url.URL{Scheme: "http", User: url.UserPassword("tw", token), Host: gw}).String()
	port := strconv.Itoa(proto.IngressPort)
	noProxy := "127.0.0.1:" + port + ",localhost:" + port + "," + gw
	env := map[string]string{
		"PATH":     "/usr/bin:/bin",
		"HOME":     proto.DODir,
		"TMPDIR":   "/tmp",
		"TZ":       "UTC",
		"NODE_ENV": "production",
		// fetch()/http honour HTTP(S)_PROXY with this (Node ≥ 24).
		"NODE_USE_ENV_PROXY": "1",
		"HTTP_PROXY":         proxy, "HTTPS_PROXY": proxy, "http_proxy": proxy, "https_proxy": proxy,
		"NO_PROXY": noProxy, "no_proxy": noProxy,
		"TW_EGRESS_PROXY": proxy,
		"TW_CALLER_KEY":   base64.RawURLEncoding.EncodeToString(key),
		"TW_DATA_DIR":     proto.DODir,
		"TW_WORKLOAD":     inst.w.name,
		"TW_DEPLOYMENT":   inst.depID,
		// The app must be reachable from the gateway, not only on loopback.
		"PORT": port, "HOST": "0.0.0.0",
	}
	if wl := inst.w.currentWL(); wl != nil {
		env["TW_NODE_NAME"] = wl.MagicDNS
	}
	for k, v := range nodeEnv(inst.app) { // node.env, deploy vars (secrets.go)
		if _, reserved := env[k]; !reserved {
			env[k] = v
		}
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// waitNodeVMHealthy waits until the app answers its health path through
// hostd's own path into the guest (any status counts, as in the process
// tier).
func (inst *instance) waitNodeVMHealthy(d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://app"+inst.app.Node.Health, nil)
		resp, err := inst.direct.Do(req)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, runtimeDrainMax)) // instadmin.go (#1107)
			resp.Body.Close()
			cancel()
			inst.node.mu.Lock()
			inst.node.readyDur = time.Since(inst.node.started)
			inst.node.mu.Unlock()
			return nil
		}
		cancel()
		if inst.stopping.Load() {
			return errInstanceStopped
		}
		if err := inst.startupError(); err != nil { // restart.go: the VM kept exiting
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("node app did not answer %s in its microVM: %v; console: %s", inst.app.Node.Health, err, inst.consoleTail(4096))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// consoleTail is the end of the VM's serial console (guestd's and the
// app's output).
func (inst *instance) consoleTail(n int) string {
	vm := inst.currentVM()
	if vm == nil {
		return ""
	}
	b, _ := os.ReadFile(vm.Info().Console)
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}

// runtimeHealthy is one health check of the instance's runtime: the
// workerd platform health, or any answer from a Node app (both tiers).
func (inst *instance) runtimeHealthy() bool {
	if inst.node == nil {
		code, _, err := inst.admin(map[string]any{"kind": "admin", "op": "health"})
		return err == nil && code == 200
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://app"+inst.app.Node.Health, nil)
	resp, err := inst.direct.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, runtimeDrainMax))
	resp.Body.Close()
	return true
}

// nodeEgressState is WorkloadStatus.Egress of a Node app: always enforced
// in a microVM (the gateway resets every connection but the proxy's),
// else the process sandbox's.
func nodeEgressState(tier, sandbox string) string {
	if tier == bundle.TierMicroVM {
		return EgressEnforced
	}
	return EgressEnforcement(sandbox)
}

// proxyAddr is the app's egress proxy address: hostd's loopback listener,
// or a Node guest's gateway port.
func (np *nodeProc) proxyAddr() string {
	if np.proxy != nil {
		return np.proxy.Addr().String()
	}
	return net.JoinHostPort(proto.GatewayIP, strconv.Itoa(proto.EgressNode))
}
