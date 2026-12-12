package dobucket

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// DeleteScope deletes every key under a workload's scope (Scope + "/"): a
// forgotten workload's replicated Durable Object storage (issue #840). It
// returns how many keys it deleted. Keys outside the scope are never
// listed, so never deleted. On a versioned bucket, noncurrent versions
// stay until the bucket's lifecycle rules remove them.
func (c *Config) DeleteScope(ctx context.Context, tenant, workload string) (int, error) {
	scope, err := c.Scope(tenant, workload)
	if err != nil {
		return 0, err
	}
	ck := &checker{cfg: c, client: &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}}}
	n, token := 0, ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {scope + "/"}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		st, _, b, err := ck.do(ctx, "GET", "", q, nil, nil)
		if err != nil {
			return n, err
		}
		if st != 200 {
			return n, fmt.Errorf("listing %s/: status %d", scope, st)
		}
		var out struct {
			Contents              []struct{ Key string }
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(b, &out); err != nil {
			return n, fmt.Errorf("listing %s/: %v", scope, err)
		}
		for _, o := range out.Contents {
			if len(o.Key) <= len(scope)+1 || o.Key[:len(scope)+1] != scope+"/" {
				continue // not ours, whatever the server answered
			}
			st, _, _, err := ck.do(ctx, "DELETE", o.Key, nil, nil, nil)
			if err != nil {
				return n, err
			}
			if st != 200 && st != 204 && st != 404 {
				return n, fmt.Errorf("deleting %s: status %d", o.Key, st)
			}
			n++
		}
		if !out.IsTruncated || out.NextContinuationToken == "" {
			return n, nil
		}
		token = out.NextContinuationToken
	}
}
