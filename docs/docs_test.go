package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestShowAndSearch(t *testing.T) {
	if s, ok := Show("errors.md#acl_denied"); !ok || !strings.HasPrefix(s, "### acl_denied\n") || strings.Contains(s, "### already_joined") {
		t.Fatalf("Show(errors.md#acl_denied) = %q, %v", s, ok)
	}
	if _, ok := Show("docs/tailworks-jsonc.md#tags-and-tw-init"); !ok {
		t.Fatal("Show with a docs/ prefix and a slug anchor")
	}
	if _, ok := Show("errors.md#no-such-code"); ok {
		t.Fatal("Show found a missing anchor")
	}
	hits := Search("acl_denied", 5)
	if len(hits) == 0 || hits[0].Ref() != "errors.md#acl_denied" {
		t.Fatalf("Search(acl_denied) best hit: %+v", hits)
	}
	if s, ok := Show("../README.md#quick-start"); !ok || !strings.Contains(s, "tw deploy") {
		t.Fatalf("Show(../README.md#quick-start…) = %q, %v", s, ok)
	}
	// Aliases (issue #871), case-insensitive.
	readme, _ := Read("../README.md")
	docsMap, _ := Read("README.md")
	quick, _ := Show("../README.md#quick-start")
	for ref, want := range map[string]string{
		"README":      readme,
		"readme":      readme,
		"quick-start": quick,
		"QuickStart":  quick,
		"docs-map":    docsMap,
		"map":         docsMap,
	} {
		if got, ok := Show(ref); !ok || got != want {
			t.Errorf("Show(%s) = %.40q…, %v; want %.40q…", ref, got, ok, want)
		}
	}
	if s, ok := Show("README.md"); !ok || !strings.HasPrefix(s, "# tw docs map\n\n"+docsMapHint+"\n") {
		t.Errorf("Show(README.md) = %.120q, %v; want the docs map with the README hint", s, ok)
	}
	if s, ok := Show("readme#quick-start"); !ok || s != quick {
		t.Errorf("Show(readme#quick-start) = %.40q, %v", s, ok)
	}
	if _, ok := Show("../go.mod"); ok {
		t.Fatal("Show read a repo-root file that isn't a doc")
	}
	if Search("zzz-no-such-word", 5) != nil {
		t.Fatal("Search found a word that isn't there")
	}
}

// llms.txt (repo root) indexes the docs for agents: every link resolves,
// and every user-facing doc is listed.
func TestLLMsTxt(t *testing.T) {
	b, err := os.ReadFile("../llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.HasPrefix(s, "# tailworks\n") {
		t.Fatal("llms.txt must start with `# tailworks`")
	}
	base := "https://github.com/rosskukulinski/tailworks/blob/master/"
	linked := map[string]bool{}
	for _, m := range regexp.MustCompile(`\]\(([^)]+)\)`).FindAllStringSubmatch(s, -1) {
		p, ok := strings.CutPrefix(m[1], base)
		if !ok {
			t.Errorf("llms.txt link %s: want %s<path>", m[1], base)
			continue
		}
		p, _, _ = strings.Cut(p, "#")
		if _, err := os.Stat(filepath.Join("..", p)); err != nil {
			t.Errorf("llms.txt links %s, which doesn't exist", p)
		}
		linked[p] = true
	}
	for _, d := range List() {
		if !linked[RepoPath(d.Path)] {
			t.Errorf("llms.txt doesn't list %s", RepoPath(d.Path))
		}
	}
}

// TestSearchRanksGuides: a word that names a guide finds that guide first,
// not a passing mention in another guide.
func TestSearchRanksGuides(t *testing.T) {
	for q, want := range map[string]string{"secret": "secrets.md", "kv": "kv.md", "logs": "observability.md", "upgrade": "upgrading.md", "public webhook": "public-ingress.md", "quick start": "../README.md", "changelog": "../CHANGELOG.md"} {
		hits := Search(q, 3)
		found := false
		for _, h := range hits {
			found = found || h.Doc == want
		}
		if !found {
			var got []string
			for _, h := range hits {
				got = append(got, h.Ref())
			}
			t.Errorf("search %q: want %s in the top 3, got %v", q, want, got)
		}
	}
}

// TestDesignNotEmbedded: the CLI embeds the guides only (issue #479); a
// design or contract ref points at GitHub.
func TestDesignNotEmbedded(t *testing.T) {
	for _, d := range List() {
		if strings.HasPrefix(d.Path, "design/") || strings.HasPrefix(d.Path, "contracts/") {
			t.Errorf("%s is embedded", d.Path)
		}
	}
	if _, ok := Show("design/RFC.md"); ok {
		t.Error("Show(design/RFC.md) found an embedded doc")
	}
	if u := OnGitHubOnly("docs/contracts/mgmt-api.md#secrets"); u != GitHubBlob+"docs/contracts/mgmt-api.md#secrets" {
		t.Errorf("OnGitHubOnly(contracts/...) = %q", u)
	}
	if u := OnGitHubOnly("errors.md"); u != "" {
		t.Errorf("OnGitHubOnly(errors.md) = %q, want empty", u)
	}
}
