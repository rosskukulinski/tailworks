package docs

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	adrDir = "design/adr/"
	// adrTemplateDate: ADRs dated this day or later follow TEMPLATE.md in
	// full (issue #920). Earlier ADRs need the core sections and a status
	// from the vocabulary; where they record alternatives they use the
	// labels they were written with.
	adrTemplateDate = "2026-12-12"
	// adrMaxLines: above this an ADR is an options document; the analysis
	// goes to docs/design/notes/<slug>.md and the ADR keeps the decision
	// (TEMPLATE.md; ADR-060 was the first case).
	adrMaxLines = 400
	// adrDraftMaxAge: a draft (<slug>.md) is re-dated when it is revised
	// and numbered when it merges; one older than this is stale.
	adrDraftMaxAge = 14 * 24 * time.Hour
	// adrVocabulary is what a status line and an index row's Status cell
	// start with (TEMPLATE.md, README.md).
	adrVocabulary = "Proposed, Accepted, Amended, Superseded [in part] by ADR-NNN, Deferred, Withdrawn or Rejected"
)

var (
	adrStatusWord = regexp.MustCompile(`^(Proposed|Accepted|Amended|Superseded|Deferred|Withdrawn|Rejected)\b`)
	adrRow        = regexp.MustCompile(`(?m)^\| \[([^\]]+)\]\(([^)]+)\) \| (.*) \| (\d{4}-\d{2}-\d{2}) \| (.*) \|$`)
	adrNumbered   = regexp.MustCompile(`^(\d{3})-[a-z0-9-]+\.md$`)
	adrDraft      = regexp.MustCompile(`^[a-z][a-z0-9-]*\.md$`)
	adrDate       = regexp.MustCompile(`(?m)^\*\*Date:\*\*\s*(\d{4}-\d{2}-\d{2})`)
	adrH2         = regexp.MustCompile(`^#{2,3}\s+(.+?)\s*$`)
	adrLabel      = regexp.MustCompile(`^\*\*([^*]+)\*\*`)
	adrSectionNum = regexp.MustCompile(`^\d+\.\s*`)
)

// adrSections are the sections TEMPLATE.md requires. A section is a `## `
// or `### ` heading, or a bold label at the start of a line (`**Context:**`,
// `**Context.**`), whose text, lower-cased and without a leading section
// number, starts with one of the prefixes. The prefixes beyond the
// template's own names are the labels the earlier ADRs used for the same
// thing ("Decisions.", "Options considered.", "Trade-offs:").
var adrSections = []struct {
	name     string
	prefixes []string
	newOnly  bool // required only for ADRs dated adrTemplateDate or later
}{
	{"Context", []string{"context"}, false},
	{"Decision", []string{"decision"}, false},
	{"Alternatives considered", []string{"alternatives", "options", "variants", "rejected"}, true},
	{"Consequences and residual risks", []string{"consequences", "trade-offs"}, false},
}

// TestADRIndex: every row of docs/design/adr/README.md links an ADR file
// that exists, every numbered ADR file has a row, and rows are in number
// order. An un-numbered draft (`<slug>.md`, AGENTS.md rule 5) needs no row,
// only a first line naming it `# ADR-<slug>`, so a design PR can pass CI
// before the draft gets its number; a draft older than adrDraftMaxAge by
// its Date line fails, so one can't sit unnumbered for weeks (issue #920).
//
// Every ADR follows docs/design/adr/TEMPLATE.md: a Date, a Status that
// starts with a word of the vocabulary (in the file and in its index row)
// and the sections in adrSections. An ADR dated adrTemplateDate or later
// also records its alternatives, says in its status what is built, and
// stays within adrMaxLines.
func TestADRIndex(t *testing.T) {
	b, err := os.ReadFile(adrDir + "README.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	last := ""
	for _, m := range adrRow.FindAllStringSubmatch(string(b), -1) {
		num, file, status := m[1], m[2], m[5]
		fm := adrNumbered.FindStringSubmatch(file)
		if fm == nil || fm[1] != num {
			t.Errorf("index row %q links %q: want a file named %s-<slug>.md", num, file, num)
		}
		if num <= last {
			t.Errorf("index row %s comes after %s: keep rows in number order", num, last)
		}
		last = num
		if _, err := os.Stat(adrDir + file); err != nil {
			t.Errorf("index row %s: %v", num, err)
		}
		if !adrStatusWord.MatchString(status) {
			t.Errorf("index row %s: status %q should start with one of %s (TEMPLATE.md)", num, status, adrVocabulary)
		}
		rows[file] = true
	}
	if len(rows) < 40 {
		t.Fatalf("found only %d index rows", len(rows))
	}
	ents, err := os.ReadDir(adrDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		n := e.Name()
		if n == "README.md" || n == "TEMPLATE.md" || !strings.HasSuffix(n, ".md") {
			continue
		}
		path := adrDir + n
		h, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body := string(h)
		if !adrNumbered.MatchString(n) {
			if !adrDraft.MatchString(n) {
				t.Errorf("%s: name an ADR NNN-<slug>.md, or <slug>.md while it's a draft", path)
				continue
			}
			if want := "# ADR-" + strings.TrimSuffix(n, ".md"); !strings.HasPrefix(body, want) {
				t.Errorf("%s: first line should start %q", path, want)
			}
			checkADR(t, path, body, true)
			continue
		}
		if !rows[n] {
			t.Errorf("%s has no row in %sREADME.md", path, adrDir)
		}
		if want := "# ADR-" + n[:3] + ":"; !strings.HasPrefix(body, want) {
			t.Errorf("%s: first line should start %q", path, want)
		}
		checkADR(t, path, body, false)
	}
}

// checkADR checks one ADR, numbered or draft, against TEMPLATE.md.
func checkADR(t *testing.T, path, body string, draft bool) {
	dm := adrDate.FindStringSubmatch(body)
	if dm == nil {
		t.Errorf("%s: no `**Date:** YYYY-MM-DD` line (TEMPLATE.md)", path)
		return
	}
	date, err := time.Parse("2006-01-02", dm[1])
	if err != nil {
		t.Errorf("%s: Date %q: %v", path, dm[1], err)
		return
	}
	status := adrStatusText(body)
	switch {
	case status == "":
		t.Errorf("%s: no `**Status:**` line (TEMPLATE.md)", path)
	case !adrStatusWord.MatchString(status):
		t.Errorf("%s: status %q should start with one of %s (TEMPLATE.md)", path, clip(status), adrVocabulary)
	}
	full := dm[1] >= adrTemplateDate // ISO dates order as strings
	names := adrSectionNames(body)
	for _, s := range adrSections {
		if s.newOnly && !full {
			continue
		}
		if !hasAnyPrefix(names, s.prefixes) {
			t.Errorf("%s: no %q section: add a `## %s` heading or a `**%s:**` label (TEMPLATE.md)", path, s.name, s.name, s.name)
		}
	}
	if full {
		if !strings.Contains(strings.ToLower(status), "built") {
			t.Errorf("%s: an ADR dated %s or later says in its status what is built, partly built or not built, and where the results are (TEMPLATE.md)", path, adrTemplateDate)
		}
		if n := strings.Count(strings.TrimRight(body, "\n"), "\n") + 1; n > adrMaxLines {
			t.Errorf("%s: %d lines; over %d, the options analysis goes to docs/design/notes/<slug>.md and the ADR keeps the decision (TEMPLATE.md)", path, n, adrMaxLines)
		}
	}
	if draft {
		if age := time.Since(date); age > adrDraftMaxAge {
			t.Errorf("%s: draft dated %s is %d days old: number it when it merges (AGENTS.md rule 5), re-date it when you revise it, or close it", path, dm[1], int(age.Hours()/24))
		}
	}
}

// adrStatusText is the `**Status:**` line and its continuation lines, up
// to the next blank line, label or heading.
func adrStatusText(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "**Status:**") {
			continue
		}
		text := strings.TrimSpace(strings.TrimPrefix(l, "**Status:**"))
		for _, c := range lines[i+1:] {
			if c == "" || strings.HasPrefix(c, "**") || strings.HasPrefix(c, "#") {
				break
			}
			text += " " + c
		}
		return text
	}
	return ""
}

// adrSectionNames lists the headings and bold labels of body, lower-cased
// and without a leading section number.
func adrSectionNames(body string) []string {
	var names []string
	for _, line := range strings.Split(body, "\n") {
		m := adrH2.FindStringSubmatch(line)
		if m == nil {
			m = adrLabel.FindStringSubmatch(line)
		}
		if m == nil {
			continue
		}
		n := strings.ToLower(strings.TrimSpace(m[1]))
		names = append(names, adrSectionNum.ReplaceAllString(n, ""))
	}
	return names
}

func hasAnyPrefix(names, prefixes []string) bool {
	for _, n := range names {
		for _, p := range prefixes {
			if strings.HasPrefix(n, p) {
				return true
			}
		}
	}
	return false
}

func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}
