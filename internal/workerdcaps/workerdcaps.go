// Package workerdcaps tells which of the cluster-mode changes that
// tailworks patches into workerd (ADR-patched-workerd,
// docs/design/upstream/) a workerd binary has.
//
// The stock npm workerd that tailworks pins has neither change; the
// patched build that releases ship as bin/workerd-cluster
// (scripts/workerd-patched.sh) has both. hostd sets the options only when
// the binary it starts has them: a stock workerd refuses a config with a
// field its schema lacks, so setting one blindly would break every cluster
// workload on a dev machine or in PR CI, which run the npm workerd.
//
// The probe reads the binary rather than running it. workerd parses its
// config against the Cap'n Proto schema compiled into it, which carries
// every field's name, and it reads the node id's environment variable by
// name, so both names appear in the binary exactly when it has the change.
// Reading takes about as long as hashing the file, and the result is
// cached per path, size and modification time.
package workerdcaps

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// Caps is what a workerd binary supports beyond the stock pin.
type Caps struct {
	// Degrade: ClusterConfig.degradeOnLeaseLoss (#696). An instance that
	// cannot keep its lease stops its Durable Objects and stays up.
	Degrade bool
	// NodeID: ClusterConfig.nodeId and WORKERD_CLUSTER_NODE_ID (#697). A
	// process restarted under its predecessor's id takes its place at once.
	NodeID bool
}

// All reports whether c has every change tailworks patches in.
func (c Caps) All() bool { return c.Degrade && c.NodeID }

// String lists c's changes as TW_DOC_UPSTREAM spells them ("degrade,node-id").
func (c Caps) String() string {
	switch {
	case c.All():
		return "degrade,node-id"
	case c.Degrade:
		return "degrade"
	case c.NodeID:
		return "node-id"
	}
	return "none"
}

// The names that mark each change (workerd.capnp's field names; the
// variable's name in the CLI).
var (
	degradeMark = []byte("degradeOnLeaseLoss")
	nodeIDMark  = []byte("WORKERD_CLUSTER_NODE_ID")
)

// NodeIDEnv is the environment variable that gives a patched workerd its
// stable cluster node id (32 lowercase hex digits).
const NodeIDEnv = "WORKERD_CLUSTER_NODE_ID"

type key struct {
	path string
	size int64
	mod  time.Time
}

var cache sync.Map // key -> Caps

// Probe returns the changes the workerd at path has.
func Probe(path string) (Caps, error) {
	if path == "" {
		return Caps{}, errors.New("workerdcaps: no workerd path")
	}
	st, err := os.Stat(path)
	if err != nil {
		return Caps{}, err
	}
	if !st.Mode().IsRegular() {
		return Caps{}, fmt.Errorf("workerdcaps: %s is not a file", path)
	}
	k := key{path, st.Size(), st.ModTime()}
	if v, ok := cache.Load(k); ok {
		return v.(Caps), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Caps{}, err
	}
	defer f.Close()
	found, err := scan(f, degradeMark, nodeIDMark)
	if err != nil {
		return Caps{}, fmt.Errorf("workerdcaps: reading %s: %w", path, err)
	}
	c := Caps{Degrade: found[0], NodeID: found[1]}
	cache.Store(k, c)
	return c, nil
}

// scan reports which of marks occur in r, reading it in chunks that
// overlap by the longest mark, so one that straddles two chunks is found.
func scan(r io.Reader, marks ...[]byte) ([]bool, error) {
	found := make([]bool, len(marks))
	overlap := 0
	for _, m := range marks {
		overlap = max(overlap, len(m)-1)
	}
	buf := make([]byte, overlap+1<<20)
	kept := 0
	for {
		n, err := io.ReadFull(r, buf[kept:])
		window := buf[:kept+n]
		done := true
		for i, m := range marks {
			if !found[i] {
				found[i] = bytes.Contains(window, m)
				done = done && found[i]
			}
		}
		if done {
			return found, nil
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		kept = min(overlap, len(window))
		copy(buf, window[len(window)-kept:])
	}
}
