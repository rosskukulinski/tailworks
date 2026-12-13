package queuecfg_test

// Fuzz harnesses for the Queues config a tenant's wrangler.jsonc carries
// (THREAT-MODEL.md B4). hostd (bundle.Parse) and mgmt (BundleQueues) read
// it through FromWrangler, so a config either accepts must be one its own
// Validate accepts, must round-trip through JSON unchanged (mgmt stores
// what hostd reads back), and must only name queues the API's documented
// rule accepts.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/queuecfg"
	"github.com/tailscale/hujson"
)

// docName is the queue name rule as the API documents it
// (api/openapi.yaml `queueName`: "lowercase letters, digits and dashes, at
// most 63 (Cloudflare's rule)", pattern ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$),
// written out by hand so the harness shares no regexp with the code.
func docName(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-':
			if i == 0 || i == len(s)-1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// jsIdent is a binding name: a JS identifier of at most 128 bytes
// (api/openapi.yaml `binding`: ^[A-Za-z_$][A-Za-z0-9_$]{0,127}$).
func jsIdent(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '$'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func FuzzValidName(f *testing.F) {
	for _, s := range []string{"", "a", "0", "jobs", "my-queue-1", "-x", "x-", "A", "a_b", "a--b", "a.b", strings.Repeat("a", 63), strings.Repeat("a", 64), "é", "a\x00", "a\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := queuecfg.ValidName(s), docName(s); got != want {
			t.Fatalf("ValidName(%q) = %v, the documented rule says %v", s, got, want)
		}
	})
}

func FuzzFromWrangler(f *testing.F) {
	for _, s := range []string{
		`{"name":"x","queues":{"producers":[{"binding":"Q","queue":"jobs","delivery_delay":5}],"consumers":[{"queue":"jobs","max_batch_size":5,"max_batch_timeout":0,"max_retries":0,"dead_letter_queue":"jobs-dlq","retry_delay":60,"max_concurrency":2},{"queue":"pull","type":"http_pull"}]}}`,
		`{"name":"x"}`,
		`{"queues":null}`,
		`{"queues":{"producers":[],"consumers":[]}}`,
		`{"queues":{"producers":[{"binding":"Q","queue":"a"},{"binding":"R","queue":"a"}]}}`,
		`{"queues":{"consumers":[{"queue":"q","max_batch_timeout":61}]}}`,
		`{"queues":{"consumers":[{"queue":"q","type":"push"}]}}`,
		`{"queues":"q"}`,
		"{\n // comment\n \"queues\": {\"producers\": [{\"binding\": \"Q\", \"queue\": \"q\",},],},\n}",
		`{"queues":{"producers":[{"binding":"` + strings.Repeat("Q", 129) + `","queue":"q"}]}}`,
		`{"queues":{"producers":[{"binding":"__TW_Q","queue":"q"}]}}`,
		`{"queues":{"Producers":[{"Binding":"A","queue":"a"}],"consumers":[]}}`, // case-insensitive keys, an empty list
		``,
		`[]`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		// FromWrangler wants plain JSON but must survive any bytes (a
		// comment or trailing comma is an error, not a panic).
		raw, rawErr := queuecfg.FromWrangler([]byte(doc))
		std, err := hujson.Standardize([]byte(doc))
		if err != nil {
			return
		}
		c, err := queuecfg.FromWrangler(std)
		if err != nil {
			return
		}
		if rawErr == nil && !reflect.DeepEqual(raw, c) {
			t.Fatalf("plain JSON reads differently raw (%+v) and standardized (%+v)", raw, c)
		}
		if c == nil {
			return // no queues
		}
		checkConfig(t, c)
		// Round trip: the config mgmt stores is the one hostd reads back.
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		again, err := queuecfg.Parse(b)
		if err != nil || !reflect.DeepEqual(norm(c), norm(again)) {
			t.Fatalf("Parse(Marshal(c)) = %+v, %v; c = %+v", again, err, c)
		}
	})
}

// norm makes an empty list nil: `"consumers": []` decodes to an empty
// slice that omitempty then drops, which is the same config.
func norm(c *queuecfg.Config) *queuecfg.Config {
	n := *c
	if len(n.Producers) == 0 {
		n.Producers = nil
	}
	if len(n.Consumers) == 0 {
		n.Consumers = nil
	}
	return &n
}

// checkConfig holds every accepted config to the package's own contract.
func checkConfig(t *testing.T, c *queuecfg.Config) {
	t.Helper()
	if c.Empty() {
		t.Fatalf("an empty config was returned instead of nil")
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("an accepted config fails its own Validate: %v", err)
	}
	binds := map[string]bool{}
	for i, p := range c.Producers {
		if !jsIdent(p.Binding) || strings.HasPrefix(p.Binding, "__TW") {
			t.Fatalf("producers[%d]: binding %q is not an allowed binding name", i, p.Binding)
		}
		if binds[p.Binding] {
			t.Fatalf("producers[%d]: binding %q twice", i, p.Binding)
		}
		binds[p.Binding] = true
		if !docName(p.Queue) {
			t.Fatalf("producers[%d]: queue %q breaks the documented name rule", i, p.Queue)
		}
		if p.DeliveryDelay < 0 || p.DeliveryDelay > queuecfg.MaxDelaySeconds {
			t.Fatalf("producers[%d]: delivery_delay %d out of range", i, p.DeliveryDelay)
		}
		if c.ProducerBinding(p.Binding) != &c.Producers[i] || c.ProducerOf(p.Queue) == nil {
			t.Fatalf("producers[%d]: lookups don't find it", i)
		}
	}
	consumed := map[string]bool{}
	push := 0
	for i, k := range c.Consumers {
		if !docName(k.Queue) {
			t.Fatalf("consumers[%d]: queue %q breaks the documented name rule", i, k.Queue)
		}
		if consumed[k.Queue] {
			t.Fatalf("consumers[%d]: queue %q consumed twice", i, k.Queue)
		}
		consumed[k.Queue] = true
		if c.ConsumerOf(k.Queue) != &c.Consumers[i] {
			t.Fatalf("consumers[%d]: ConsumerOf doesn't find it", i)
		}
		switch k.Type {
		case "", "worker", "http_pull":
		default:
			t.Fatalf("consumers[%d]: type %q", i, k.Type)
		}
		if k.Push() {
			push++
		}
		// The effective settings stay inside the documented limits
		// (docs/limits.md "Queues"), defaults included.
		if n := k.BatchSize(); n < 1 || n > queuecfg.MaxBatchSize {
			t.Fatalf("consumers[%d]: BatchSize %d", i, n)
		}
		if d := k.BatchTimeout(); d < 0 || d > queuecfg.MaxBatchTimeoutSecs*time.Second {
			t.Fatalf("consumers[%d]: BatchTimeout %v", i, d)
		}
		if n := k.Retries(); n < 0 || n > queuecfg.MaxRetries {
			t.Fatalf("consumers[%d]: Retries %d", i, n)
		}
		if n := k.Concurrency(); n < 1 || n > queuecfg.MaxConcurrency {
			t.Fatalf("consumers[%d]: Concurrency %d", i, n)
		}
		if k.RetryDelay < 0 || k.RetryDelay > queuecfg.MaxDelaySeconds {
			t.Fatalf("consumers[%d]: retry_delay %d", i, k.RetryDelay)
		}
		if k.DeadLetterQueue != "" && (!docName(k.DeadLetterQueue) || k.DeadLetterQueue == k.Queue) {
			t.Fatalf("consumers[%d]: dead_letter_queue %q", i, k.DeadLetterQueue)
		}
	}
	if len(c.PushConsumers()) != push {
		t.Fatalf("PushConsumers: %d, want %d", len(c.PushConsumers()), push)
	}
}
