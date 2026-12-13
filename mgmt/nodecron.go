package mgmt

import (
	"encoding/json"
	"fmt"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/tailscale/hujson"
)

// bundleNodeCrons reads a Node-runtime bundle's cron triggers
// (tailworks.jsonc node.crons, #973) with hostd's validator. ok is false
// when the bundle isn't a Node-runtime bundle, so its crons are
// wrangler.jsonc's.
func bundleNodeCrons(files map[string][]byte) (crons []string, ok bool, err error) {
	b, has := files["tailworks.jsonc"]
	if !has {
		return nil, false, nil
	}
	std, err := hujson.Standardize(b)
	if err != nil {
		return nil, false, nil // BundleConfig reports it
	}
	var t struct {
		Runtime string `json:"runtime"`
		Node    struct {
			Crons []bundle.NodeCron `json:"crons"`
		} `json:"node"`
	}
	if err := json.Unmarshal(std, &t); err != nil || t.Runtime != bundle.RuntimeNode {
		return nil, false, nil
	}
	crons, _, err = bundle.NodeCrons(t.Node.Crons)
	if err != nil {
		return nil, true, fmt.Errorf("tailworks.jsonc: %w", err)
	}
	return crons, true, nil
}
