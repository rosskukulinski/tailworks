package netd

import (
	"fmt"
	"sync"
	"time"
)

// A per-workload cap on new internet flows (ADR-049/ADR-052 amendment of
// 2026-12-13, issue #914; the rate cap #339 deferred). Every object of a
// workload draws on one token bucket (InternetPolicy.FlowKey) each time
// netd opens a new flow to the internet: a fetch() connection that isn't
// a reused keep-alive one, a connect() socket, a Node app's CONNECT.
// Tailnet flows are not counted: the tailnet policy owns those. A flow
// over the cap is refused with internet_flow_limit before DNS and before
// any dial, so a flood costs the host nothing but the refusal.
//
// A refused flood is never a silent drop and never one audit record per
// refusal. The refusals from the first one until the bucket is full again
// (the flood stopped: no flow for burst/rate seconds) or, for a flood that
// goes on, the end of InternetFlowCapWindow, are one episode: the registry
// logs once when it starts, and once more with the count when it ends,
// when it also hands the roll-up to InternetConfig.OnFlowCap (hostd writes
// one deny record per episode, as public ingress does for a refused flood,
// LEDGER C03). A flow the refill admits in the middle of a flood doesn't
// end the episode, so the cap itself can't grow the audit log: a sustained
// flood is one record a minute.

// CodeInternetFlowLimit (429) is a new internet flow refused because the
// workload is over its cap.
const CodeInternetFlowLimit = "internet_flow_limit"

const (
	// DefaultInternetFlowRate is how many new internet flows a workload
	// may open per second, sustained, all of its objects together, when
	// neither the host (tw-hostd -internet-flow-rate) nor the policy says
	// otherwise. Generous on purpose: a Durable Object fan-out or a driver
	// without a pool stays well under it; a port scan or a credential
	// stuffer from the host's address doesn't.
	DefaultInternetFlowRate = 200
	// InternetFlowBurstFactor is how many seconds' worth of flows the
	// bucket holds (bursts of 1000 at the default rate).
	InternetFlowBurstFactor = 5
	// InternetFlowCapWindow bounds one episode: a flood that goes on
	// longer is rolled up once per window.
	InternetFlowCapWindow = time.Minute
	// maxFlowBuckets bounds the table; idle buckets are evicted first.
	maxFlowBuckets = 4096
)

// InternetFlowCap is one episode of a workload over its flow cap: the
// refusals between the first refused flow and the next admitted one, or
// the end of the window.
type InternetFlowCap struct {
	Key      string    // the bucket: InternetPolicy.FlowKey, else the object ID
	Object   string    // netd object ID of the first refused flow
	Dst      string    // its destination (host:port)
	Refused  int       // flows refused in the episode
	From, To time.Time // the first refusal, and when the episode ended
	Rate     float64   // the cap in force: flows per second, sustained
	Burst    int       // and the burst
}

// flowCapTable is a registry's buckets, one per FlowKey.
type flowCapTable struct {
	mu      sync.Mutex
	buckets map[string]*flowBucket
	sweeper sync.Once
}

type flowBucket struct {
	tokens float64
	last   time.Time
	rate   float64 // the cap in force at the last take
	burst  int
	ep     *InternetFlowCap // the open episode; nil while admitting
}

// take takes one token from key's bucket at now. ok says whether the flow
// is admitted; started, whether this refusal opened an episode (log it);
// ended is an episode that closed on this call (emit it), because the
// bucket had refilled to full (the flood stopped) or the episode reached
// the window.
func (t *flowCapTable) take(key string, rate float64, burst int, now time.Time, object, dst string) (ok, started bool, ended *InternetFlowCap) {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buckets[key]
	if b == nil {
		if len(t.buckets) >= maxFlowBuckets {
			t.evict(now)
		}
		if t.buckets == nil {
			t.buckets = map[string]*flowBucket{}
		}
		b = &flowBucket{tokens: float64(burst), last: now}
		t.buckets[key] = b
	}
	b.tokens = min(float64(burst), b.tokens+max(0, now.Sub(b.last).Seconds())*rate)
	b.last, b.rate, b.burst = now, rate, burst
	if b.ep != nil && (b.tokens >= float64(burst) || now.Sub(b.ep.From) >= InternetFlowCapWindow) {
		ended = b.ep
		ended.To = now
		b.ep = nil
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, false, ended
	}
	if b.ep == nil {
		b.ep = &InternetFlowCap{Key: key, Object: object, Dst: dst, From: now, Rate: rate, Burst: burst}
		started = true
	}
	b.ep.Refused++
	return false, started, ended
}

// evict drops idle buckets (full again, no open episode), then arbitrary
// ones without an open episode down to 90%. A bucket with an open episode
// is kept, so no refusal goes unreported. t.mu held.
func (t *flowCapTable) evict(now time.Time) {
	for k, b := range t.buckets {
		if b.ep == nil && b.tokens+now.Sub(b.last).Seconds()*b.rate >= float64(b.burst) {
			delete(t.buckets, k)
		}
	}
	for k, b := range t.buckets {
		if len(t.buckets) < maxFlowBuckets*9/10 {
			break
		}
		if b.ep == nil {
			delete(t.buckets, k)
		}
	}
}

// sweepEnded closes every open episode whose flood has stopped (the
// bucket would be full at now) or that has reached the window, without
// waiting for the workload's next flow, and returns them.
func (t *flowCapTable) sweepEnded(now time.Time) []InternetFlowCap {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []InternetFlowCap
	for _, b := range t.buckets {
		if b.ep == nil {
			continue
		}
		full := b.tokens+max(0, now.Sub(b.last).Seconds())*b.rate >= float64(b.burst)
		if full || now.Sub(b.ep.From) >= InternetFlowCapWindow {
			b.ep.To = now
			out = append(out, *b.ep)
			b.ep = nil
		}
	}
	return out
}

// closeAll closes every open episode (the registry is closing).
func (t *flowCapTable) closeAll(now time.Time) []InternetFlowCap {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []InternetFlowCap
	for _, b := range t.buckets {
		if b.ep != nil {
			b.ep.To = now
			out = append(out, *b.ep)
			b.ep = nil
		}
	}
	return out
}

// flowCapValues is the cap for one object: the policy's values, else the
// host's (InternetConfig), else the defaults. rate < 0: no cap.
func flowCapValues(ic *InternetConfig, pol InternetPolicy) (rate float64, burst int) {
	rate = pol.FlowRate
	if rate == 0 {
		rate = ic.FlowRate
	}
	if rate == 0 {
		rate = DefaultInternetFlowRate
	}
	burst = pol.FlowBurst
	if burst == 0 {
		burst = ic.FlowBurst
	}
	if burst == 0 {
		burst = int(rate * InternetFlowBurstFactor)
	}
	return rate, max(1, burst)
}

// takeInternetFlow applies the cap to one new internet flow of o to d
// (dialInternet calls it before DNS). nil: admitted.
func (o *Object) takeInternetFlow(d *internetDst) *Error {
	r := o.reg
	ic := r.cfg.Internet
	rate, burst := flowCapValues(ic, d.pol)
	if rate < 0 {
		return nil
	}
	key := d.pol.FlowKey
	if key == "" {
		key = o.id
	}
	r.flowCaps.sweeper.Do(func() { go r.sweepFlowCaps() })
	ok, started, ended := r.flowCaps.take(key, rate, burst, time.Now(), o.id, d.hostport())
	if started {
		r.log.Warn("internet flow cap exceeded; refusing new internet flows until the rate drops", "key", key, "object", o.id, "dst", d.hostport(), "rate_per_s", rate, "burst", burst)
	}
	if ended != nil {
		r.emitFlowCap(*ended)
	}
	if ok {
		return nil
	}
	e := newErr(CodeInternetFlowLimit, fmt.Sprintf("this workload opened more than %g new internet flows per second (bursts of %d), so new flows to the internet are refused until the rate drops. "+
		"Reuse connections (keep-alive, a driver pool with a small max, one connection held in a Durable Object), or raise the cap on the host: tw-hostd -internet-flow-rate", rate, burst))
	e.Object, e.Destination = o.id, d.hostport()
	return e
}

// emitFlowCap logs an ended episode with its count and hands it to
// InternetConfig.OnFlowCap (hostd's one audit record per episode).
func (r *Registry) emitFlowCap(ev InternetFlowCap) {
	r.log.Info("internet flow cap episode ended", "key", ev.Key, "object", ev.Object, "dst", ev.Dst, "refused", ev.Refused, "dur_ms", ev.To.Sub(ev.From).Milliseconds(), "rate_per_s", ev.Rate, "burst", ev.Burst)
	if ic := r.cfg.Internet; ic != nil && ic.OnFlowCap != nil {
		ic.OnFlowCap(ev)
	}
}

// sweepFlowCaps closes episodes whose flood stopped without another flow
// being admitted (twice per window), and every open one when the
// registry closes, so each refused flood is reported exactly once.
func (r *Registry) sweepFlowCaps() {
	t := time.NewTicker(InternetFlowCapWindow / 2)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			for _, ev := range r.flowCaps.closeAll(time.Now()) {
				r.emitFlowCap(ev)
			}
			return
		case now := <-t.C:
			for _, ev := range r.flowCaps.sweepEnded(now) {
				r.emitFlowCap(ev)
			}
		}
	}
}
