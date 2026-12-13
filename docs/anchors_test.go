package docs

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Anchor must match GitHub's slug rule, or every link check below fails
// (or passes) for the wrong reason.
func TestAnchor(t *testing.T) {
	for _, tc := range []struct{ heading, want string }{
		{"Quick start", "quick-start"},
		{"`@tailworks/tailnet/testing`", "tailworkstailnettesting"},
		{"Logs, metrics and traces (ADR-045)", "logs-metrics-and-traces-adr-045"},
		{"Cloudflare Agents SDK (`agents` 0.35.0)", "cloudflare-agents-sdk-agents-0350"},
		{"tailworks' MCP server", "tailworks-mcp-server"},
		{"Without a tailworks.jsonc", "without-a-tailworksjsonc"},
		{"RT-07 (Low/Medium) — Kill retraction", "rt-07-lowmedium--kill-retraction"},
		{"Release notes: `changes/<branch>.md`", "release-notes-changesbranchmd"},
		{"`tailnet.objects.<Class>`", "tailnetobjectsclass"},
		{"snake_case names", "snake_case-names"},
		{`<a id="python"></a>Python Workers`, "python-workers"},
		{"See [the guide](guide.md#x) first", "see-the-guide-first"},
	} {
		if got := Anchor(tc.heading); got != tc.want {
			t.Errorf("Anchor(%q) = %q, want %q", tc.heading, got, tc.want)
		}
	}
	got := anchorsTestTargets("# Setup\n\n## Setup\n\n```\n# Setup\n```\n\n## Setup\n")
	for _, a := range []string{"setup", "setup-1", "setup-2"} {
		if !got[a] {
			t.Errorf("duplicate headings: no %q in %v", a, got)
		}
	}
	if got["setup-3"] {
		t.Error("a heading inside a code fence got an anchor")
	}
}

var (
	anchorsTestHTMLID   = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	anchorsTestCodeSpan = regexp.MustCompile("`+[^`]*`+")
	anchorsTestInline   = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	anchorsTestRefDef   = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(\S+)`)
)

// anchorsTestTargets is every anchor a link into md can name: heading slugs
// (outside code fences, duplicates numbered as GitHub does) and explicit
// <a id="…"> / <a name="…">.
func anchorsTestTargets(md string) map[string]bool {
	out := map[string]bool{}
	seen := map[string]int{}
	fence := false
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		for _, m := range anchorsTestHTMLID.FindAllStringSubmatch(l, -1) {
			out[m[1]] = true
		}
		lvl := 0
		for lvl < len(l) && l[lvl] == '#' {
			lvl++
		}
		if lvl == 0 || lvl > 6 || len(l) <= lvl || l[lvl] != ' ' {
			continue
		}
		a := Anchor(strings.TrimRight(strings.TrimSpace(l[lvl:]), "#"))
		if n := seen[a]; n > 0 {
			seen[a]++
			a = a + "-" + itoa(n)
		} else {
			seen[a] = 1
		}
		out[a] = true
	}
	return out
}

// anchorsTestLinks returns the link targets in md outside code fences and
// code spans.
func anchorsTestLinks(md string) []string {
	var out []string
	fence := false
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		l = anchorsTestCodeSpan.ReplaceAllString(l, "")
		for _, m := range anchorsTestInline.FindAllStringSubmatch(l, -1) {
			out = append(out, m[1])
		}
		if m := anchorsTestRefDef.FindStringSubmatch(l); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// TestDocLinkAnchors: every relative "file.md#anchor" or "#anchor" link in
// the user-facing Markdown names a heading (or an explicit <a id>) in its
// target, so renames don't leave links that land at the top of the page.
func TestDocLinkAnchors(t *testing.T) {
	var files []string
	for _, g := range []string{
		"../README.md",
		"../CONTRIBUTING.md",
		"../SECURITY.md",
		"*.md",
		"../security/*.md",
		"../js/packages/create-tailworks/templates/*/README.md",
	} {
		m, err := filepath.Glob(g)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 20 {
		t.Fatalf("only %d Markdown files found: %v", len(files), files)
	}
	targets := map[string]map[string]bool{}
	anchorsOf := func(p string) (map[string]bool, bool) {
		if a, ok := targets[p]; ok {
			return a, a != nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			targets[p] = nil
			return nil, false
		}
		targets[p] = anchorsTestTargets(string(b))
		return targets[p], true
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range anchorsTestLinks(string(b)) {
			file, frag, ok := strings.Cut(link, "#")
			if !ok || frag == "" || strings.Contains(file, ":") {
				continue // no anchor, or an external (scheme) link
			}
			target := f
			if file != "" {
				if !strings.HasSuffix(file, ".md") {
					continue // a source file's #L10 and the like
				}
				target = filepath.Join(filepath.Dir(f), filepath.FromSlash(file))
			}
			if dec, err := url.PathUnescape(frag); err == nil {
				frag = dec
			}
			anchors, ok := anchorsOf(target)
			if !ok {
				t.Errorf("%s: link %q: no file %s", f, link, target)
				continue
			}
			if !anchors[frag] {
				t.Errorf("%s: link %q: no heading or <a id> with that anchor in %s", f, link, target)
			}
		}
	}
}
