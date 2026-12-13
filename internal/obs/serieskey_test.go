package obs

import "testing"

// Label values may contain NUL (a tail event's event or outcome can), so
// the label sets below must stay two series (#1011).
func TestSeriesKeyNULCollision(t *testing.T) {
	r := NewRegistry()
	c := r.Counter("tw.invocations", "", "", "tw.object.class", "tw.invocation.event", "tw.invocation.outcome")
	a := []string{"", "a\x00b", "c"}
	b := []string{"", "a", "b\x00c"}
	c.Add(1, a...)
	c.Add(2, b...)
	snap := r.Snapshot(nil)
	if len(snap) != 1 || len(snap[0].Points) != 2 {
		t.Fatalf("snapshot %+v: want 1 metric with 2 series", snap)
	}
	// Empty values aren't exported as attributes, so key by event+outcome.
	got := map[string]float64{}
	for _, p := range snap[0].Points {
		l := map[string]string{}
		for _, a := range p.Attrs {
			l[a.Key] = a.Value.(string)
		}
		got[seriesKey([]string{l["tw.invocation.event"], l["tw.invocation.outcome"]})] = p.Value
	}
	if got[seriesKey(a[1:])] != 1 || got[seriesKey(b[1:])] != 2 {
		t.Fatalf("series values %v", got)
	}
}

func TestSeriesKeyInjective(t *testing.T) {
	sets := [][]string{
		nil,
		{""},
		{"", ""},
		{"a\x00b", "c"},
		{"a", "b\x00c"},
		{"1:a"},
		{"1", "a"},
		{"ab", ""},
		{"a", "b"},
		{"", "ab"},
	}
	seen := map[string][]string{}
	for _, s := range sets {
		k := seriesKey(s)
		if prev, ok := seen[k]; ok {
			t.Fatalf("%q and %q share key %q", prev, s, k)
		}
		seen[k] = s
		if k == "\x01overflow" {
			t.Fatalf("%q has the overflow key", s)
		}
	}
	if seriesKey([]string{"a\x00b"}) != "3:a\x00b" {
		t.Fatalf("key %q", seriesKey([]string{"a\x00b"}))
	}
}
