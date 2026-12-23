package catalog

import (
	"strings"
	"testing"
)

func TestMarkdownWithHighlights(t *testing.T) {
	notes := []Note{
		{Kind: KindFeature, Source: "f.md", Text: "feat"},
		{Kind: KindBreaking, Source: "b.md", Text: "broke"},
	}
	md := MarkdownWithHighlights("tw v0.2.0", "- one\n- two", notes)
	order := []string{"# tw v0.2.0\n\n## Highlights\n\n- one\n- two\n\n## Breaking", "## Features"}
	last := -1
	for _, h := range order {
		i := strings.Index(md[last+1:], h)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", h, md)
		}
		last += i + 1
	}
	if got := MarkdownWithHighlights("tw v0.2.0", "", notes); got != Markdown("tw v0.2.0", notes) {
		t.Errorf("no highlights: got\n%s\nwant Markdown's output", got)
	}
	if got, want := MarkdownWithHighlights("tw v0.2.0", "- one", nil), "# tw v0.2.0\n\n## Highlights\n\n- one\n"; got != want {
		t.Errorf("no fragments: got %q, want %q", got, want)
	}
	if got, want := MarkdownWithHighlights("", "- one", nil), "## Highlights\n\n- one\n"; got != want {
		t.Errorf("no title: got %q, want %q", got, want)
	}
}

func TestParseHighlights(t *testing.T) {
	got, err := ParseHighlights("h.md", []byte("\n- **Fast.** Cold starts.\n- `#tag` stays\r\n\n"))
	if err != nil || got != "- **Fast.** Cold starts.\n- `#tag` stays" {
		t.Errorf("ParseHighlights = %q, %v", got, err)
	}
	if got, err := ParseHighlights("h.md", []byte(" \n")); err != nil || got != "" {
		t.Errorf("empty: %q, %v", got, err)
	}
	for name, bad := range map[string]string{
		"front matter": "---\nkind: feature\nupgrade: []\n---\nx\n",
		"heading":      "- x\n## Security\n- y\n",
		"title":        "# Highlights\n- x\n",
	} {
		if _, err := ParseHighlights("h.md", []byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
