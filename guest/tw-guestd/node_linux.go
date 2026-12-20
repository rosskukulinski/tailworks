//go:build linux

package main

// Node guests (proto.NodeConfig; runtime "node" in the microVM tier, issue
// #972): guestd runs the app with the image's Node.js instead of workerd,
// as the same unprivileged user (unpriv_linux.go), and supervises it. The
// app listens on IngressPort; guestd reports "ready" once it answers its
// health path. An exit is restarted here with a backoff (250 ms doubling
// to 10 s, reset after 30 s up), never given up, as the process tier does
// on the host (hostd/node.go onNodeExit).

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// nodeHeapFlag is V8's old-space cap (MiB).
const nodeHeapFlag = "--max-old-space-size"

// nodeArgv is node's argv after the binary: the heap cap first (pct of
// memTotalKB, the guest's RAM), then the app's own.
func nodeArgv(nc *proto.NodeConfig, memTotalKB int64) []string {
	argv := append([]string{}, nc.Argv...)
	if nc.HeapPercent <= 0 || memTotalKB <= 0 {
		return argv
	}
	mib := memTotalKB / 1024 * int64(nc.HeapPercent) / 100
	if mib < 16 {
		mib = 16
	}
	return append([]string{nodeHeapFlag + "=" + strconv.FormatInt(mib, 10)}, argv...)
}

// nodeBackoff is the wait before restart n (1-based).
func nodeBackoff(n int) time.Duration {
	d := 250 * time.Millisecond << min(max(n-1, 0), 6)
	return min(d, 10*time.Second)
}

func memTotalKB() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	return kv(b, "MemTotal:")
}

// nodeCmd is the app's node process, as the workerd user, in AppDir, with
// the host's environment and its output on the console.
func nodeCmd(nc *proto.NodeConfig) *exec.Cmd {
	cmd := unprivCmd(proto.NodeBin, nodeArgv(nc, memTotalKB())...)
	cmd.Dir = proto.AppDir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append([]string{}, nc.Env...)
	return cmd
}

// superviseNode runs the Node app for the life of the VM.
func (g *guest) superviseNode() {
	nc := g.config().Node
	g.mu.Lock()
	g.exits = make(chan int, 1)
	g.mu.Unlock()
	restarts := 0
	for attempt := 0; ; attempt++ {
		sfx := ""
		if attempt > 0 {
			sfx = fmt.Sprintf("#%d", attempt)
		}
		st := time.Now()
		cmd := nodeCmd(nc)
		g.mu.Lock()
		err := cmd.Start()
		if err == nil {
			g.workerdPID = cmd.Process.Pid // the runtime's pid: stats, shutdown and reap use it
		}
		g.mu.Unlock()
		stage("node_spawn" + sfx)
		code, why := -1, ""
		if err != nil {
			why = "node: " + err.Error()
			logf("start node: %v", err)
		} else {
			healthy := make(chan struct{})
			stop := make(chan struct{})
			go func() {
				if waitNodeHealthy(nc.Health, stop, "node_listen"+sfx) {
					close(healthy)
				}
			}()
			select {
			case <-healthy:
				stage("healthy" + sfx)
				g.send(proto.Msg{Type: "ready", UptimeMS: time.Since(start).Milliseconds(), WorkerdMS: time.Since(st).Milliseconds(), Restarts: attempt, Stages: stageCopy()})
				code = <-g.exits
			case code = <-g.exits:
				why = "node: exited before it answered " + nc.Health
			}
			close(stop)
		}
		// "workerd-exit" is the guest runtime's exit, whichever runtime it is.
		g.send(proto.Msg{Type: "workerd-exit", ExitCode: code, Restarts: attempt, Error: why})
		g.mu.Lock()
		stopping := g.stopping
		g.mu.Unlock()
		if stopping {
			logf("node stopped for shutdown")
			select {}
		}
		if time.Since(st) > 30*time.Second {
			restarts = 0
		}
		restarts++
		d := nodeBackoff(restarts)
		logf("node exited (%d); restarting in %v", code, d)
		time.Sleep(d)
	}
}

// waitNodeHealthy polls GET health on the app's port until it answers
// (any status) or stop is closed.
func waitNodeHealthy(health string, stop <-chan struct{}, listenStage string) bool {
	cl := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tcp := fmt.Sprintf("127.0.0.1:%d", proto.IngressPort)
	if !strings.HasPrefix(health, "/") {
		health = "/" + health
	}
	listening := false
	for {
		select {
		case <-stop:
			return false
		default:
		}
		if !listening {
			c, err := net.DialTimeout("tcp", tcp, 100*time.Millisecond)
			if err != nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			c.Close()
			listening = true
			stage(listenStage)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+tcp+health, nil)
		resp, err := cl.Do(req)
		cancel()
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
}
