package workerdcaps

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestScanFindsMarksAcrossChunks(t *testing.T) {
	big := bytes.Repeat([]byte{0}, 1<<20+20) // the mark straddles the first read's end (1 MiB + 22)
	body := append(append(append([]byte{}, big...), degradeMark...), bytes.Repeat([]byte{1}, 3<<20)...)
	body = append(body, nodeIDMark...)
	got, err := scan(iotest.HalfReader(bytes.NewReader(body)), degradeMark, nodeIDMark)
	if err != nil {
		t.Fatal(err)
	}
	if !got[0] || !got[1] {
		t.Fatalf("scan = %v, want both found", got)
	}
	got, err = scan(bytes.NewReader(big), degradeMark, nodeIDMark)
	if err != nil || got[0] || got[1] {
		t.Fatalf("scan of no marks = %v, %v", got, err)
	}
}

func TestProbe(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, tc := range []struct {
		body string
		want Caps
	}{
		{"stock workerd", Caps{}},
		{"x degradeOnLeaseLoss y", Caps{Degrade: true}},
		{"WORKERD_CLUSTER_NODE_ID", Caps{NodeID: true}},
		{"degradeOnLeaseLoss WORKERD_CLUSTER_NODE_ID", Caps{Degrade: true, NodeID: true}},
	} {
		p := write(strings.ReplaceAll(tc.body, " ", "_"), tc.body)
		got, err := Probe(p)
		if err != nil || got != tc.want {
			t.Errorf("Probe(%q) = %+v, %v; want %+v", tc.body, got, err, tc.want)
		}
	}
	if _, err := Probe(filepath.Join(dir, "missing")); err == nil {
		t.Error("Probe of a missing file: no error")
	}
	if _, err := Probe(dir); err == nil {
		t.Error("Probe of a directory: no error")
	}
	if s := (Caps{Degrade: true, NodeID: true}).String(); s != "degrade,node-id" {
		t.Errorf("String = %q", s)
	}
}
