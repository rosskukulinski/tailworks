package catalog

import (
	"fmt"
	"strings"
)

// HighlightsFile is the hand-written summary of a release
// (changes/highlights.md, changes/README.md). It is not a fragment: it has
// no front matter, and release-notes.sh renders it first, as "## Highlights".
const HighlightsFile = "highlights.md"

// HighlightsSection is the heading MarkdownWithHighlights gives it.
const HighlightsSection = "Highlights"

// ParseHighlights checks a highlights file and returns its text, trimmed.
// The file is the section's body only: markdown without front matter or
// headings (the heading is added when rendering, and a heading of its own
// could pose as another section, such as Security: HasSecurityNotes). An
// empty file gives "" (no section).
func ParseHighlights(source string, b []byte) (string, error) {
	s := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	if strings.HasPrefix(s, "---\n") || s == "---" {
		return "", fmt.Errorf("%s: highlights take no front matter (is this a fragment? name it changes/<branch>.md)", source)
	}
	for i, line := range strings.Split(s, "\n") {
		if t := strings.TrimLeft(line, " "); strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "##") {
			return "", fmt.Errorf("%s:%d: no headings in highlights (release-notes.sh adds \"## %s\"), got %q", source, i+1, line, HighlightsSection)
		}
	}
	return s, nil
}

// MarkdownWithHighlights is Markdown with a "## Highlights" section first,
// under the title and before Breaking. With highlights "" it is Markdown.
func MarkdownWithHighlights(title, highlights string, notes []Note) string {
	md := Markdown(title, notes)
	if highlights == "" {
		return md
	}
	head := ""
	if title != "" {
		head = "# " + title + "\n\n"
		md = strings.TrimPrefix(strings.TrimPrefix(md, "# "+title+"\n"), "\n")
	}
	out := head + "## " + HighlightsSection + "\n\n" + highlights + "\n\n" + md
	return strings.TrimRight(out, "\n") + "\n"
}
