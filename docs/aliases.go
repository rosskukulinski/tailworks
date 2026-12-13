package docs

import "strings"

// docsAliases are the names people guess for the docs they want first
// (issue #871), matched case-insensitively: the repository README, its
// quick start and the docs map. Plain "README.md" stays the docs map
// (docs/README.md), as `tw docs ls` lists it.
var docsAliases = map[string]string{
	"docs-map":    "README.md",
	"map":         "README.md",
	"quick-start": rootPrefix + "README.md#quick-start",
	"quickstart":  rootPrefix + "README.md#quick-start",
	"readme":      rootPrefix + "README.md",
}

// docsMapHint goes under the docs map's title when it was asked for as a
// bare "README.md", which readers often mean as the repository README.
const docsMapHint = "(This is the docs map. The repository README is `tw docs show README`.)"

// docsResolveAlias maps an alias to its ref. An anchor on the alias
// ("readme#install") replaces the alias's own. hint is true when ref
// names the docs map as a bare "README.md".
func docsResolveAlias(ref string) (resolved string, hint bool) {
	doc, anchor, hasAnchor := strings.Cut(ref, "#")
	if to, ok := docsAliases[strings.ToLower(doc)]; ok {
		if hasAnchor {
			to, _, _ = strings.Cut(to, "#")
			to += "#" + anchor
		}
		return to, false
	}
	return ref, doc == "README.md" && !hasAnchor
}

// docsWithHint puts hint on the line after the doc's title.
func docsWithHint(md, hint string) string {
	title, rest, ok := strings.Cut(md, "\n")
	if !ok || !strings.HasPrefix(title, "# ") {
		return md
	}
	return title + "\n\n" + hint + "\n" + rest
}
