package netd

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/acmecache"
	"tailscale.com/client/local"
)

// PrefetchCert requests name's HTTPS certificate in the background so the
// first TLS handshake doesn't have to wait for issuance. A new node name's
// first certificate takes 30–100 s or more, longer than a Funnel client's
// handshake timeout, so without this every early handshake fails until one
// happens to land after issuance (seen on the WIF issuer's own node). ACME
// orders also fail transiently (CreateOrder 404), so it retries a few
// times; a later handshake would retry on its own anyway, this only warms.
// Cancel ctx before closing the node: an in-flight request holds
// tsnet.Server.Close's LocalAPI shutdown for its 5 s grace (#245).
func PrefetchCert(ctx context.Context, lc *local.Client, name string, log *slog.Logger) {
	name = strings.TrimSuffix(name, ".")
	if lc == nil || name == "" {
		return
	}
	if acmecache.SkipPrefetch(log) { // test builds without TW_TEST_ACME=1 (#1060)
		return
	}
	go func() {
		st := time.Now()
		for attempt := 1; ; attempt++ {
			// Issuance runs under this context (tailscaled cancels the
			// ACME order with it); a Service name's first certificate
			// has taken 4 minutes (#749), so allow 10.
			cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			_, _, err := lc.CertPair(cctx, name)
			cancel()
			if err == nil {
				log.Info("HTTPS certificate ready", "name", name, "ms", time.Since(st).Milliseconds(), "attempts", attempt)
				return
			}
			if ctx.Err() != nil {
				return // the node is closing
			}
			log.Warn("HTTPS certificate prefetch failed", "name", name, "attempt", attempt, "err", RedactError(err))
			if attempt == 4 {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(attempt) * 20 * time.Second):
			}
		}
	}()
}
