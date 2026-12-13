package d1mig

import (
	"os"
	"slices"
	"strings"
)

// Non-deterministic SQL in migrations (ADR-038 as amended 2026-12-13,
// ADR-060 Q.15, issue #915). A D1 database that lives in mgmt's journal
// (ADR-044, the bucketless mode) is rebuilt by running its journaled
// statements again, so SQL that SQLite evaluates at run time gets new
// values on the rebuild: a `DEFAULT CURRENT_TIMESTAMP` column holds the
// time of the rebuild, a `random()` key a new number. tw deploy warns when
// a migration uses such SQL (cmd/tw/deploy_d1replay.go); docs/d1.md "How
// it works" has the rule for the app: bind such values from JS where they
// must not change.

// Finding is one migration's non-deterministic SQL.
type Finding struct {
	// Migration is the file name, as `tw d1 migrations ls` prints it.
	Migration string
	// Uses is what it uses, each once, in order of first use, spelled as
	// SQLite documents it: "CURRENT_TIMESTAMP", "random()", "datetime('now')".
	Uses []string
}

// ScanNonDeterministic lists the migrations in dir that use
// non-deterministic SQL (NonDeterministic, per statement of Split). A
// missing dir has none.
func ScanNonDeterministic(dir string) ([]Finding, error) {
	ms, err := List(dir)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, m := range ms {
		b, err := os.ReadFile(m.Path)
		if err != nil {
			return nil, err
		}
		var uses []string
		for _, s := range Split(string(b)) {
			for _, u := range NonDeterministic(s) {
				if !slices.Contains(uses, u) {
					uses = append(uses, u)
				}
			}
		}
		if len(uses) > 0 {
			out = append(out, Finding{Migration: m.Name, Uses: uses})
		}
	}
	return out, nil
}

// NonDeterministic reports the non-deterministic SQL in one statement,
// each once, in order of first use: the keywords CURRENT_TIMESTAMP,
// CURRENT_TIME and CURRENT_DATE; random() and randomblob(); and date(),
// time(), datetime(), julianday(), unixepoch() and strftime() called with
// no argument or with a 'now' argument (called on a column they are
// deterministic). Comments and quoted identifiers ("…", `…`, […]) are
// skipped, and so is a word after "." (a column named random); string
// literals are read only as the arguments of the date functions.
func NonDeterministic(sql string) []string {
	var out []string
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(sql, i, c, c)
		case c == '[':
			i = skipQuoted(sql, i, '[', ']')
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(sql)
			}
		case isWordStart(c):
			j := i
			for j < len(sql) && isWordChar(sql[j]) {
				j++
			}
			w := strings.ToUpper(sql[i:j])
			column := i > 0 && sql[i-1] == '.'
			i = j
			if column {
				continue
			}
			switch w {
			case "CURRENT_TIMESTAMP", "CURRENT_TIME", "CURRENT_DATE":
				add(w)
			case "RANDOM", "RANDOMBLOB":
				if k := skipSpace(sql, i); k < len(sql) && sql[k] == '(' {
					add(strings.ToLower(w) + "()")
				}
			case "DATE", "TIME", "DATETIME", "JULIANDAY", "UNIXEPOCH", "STRFTIME":
				// Also a type name (d DATE) and a column (t.date): only a
				// call counts. The arguments are scanned on by the loop, so
				// a random() inside them is found too.
				if k := skipSpace(sql, i); k < len(sql) && sql[k] == '(' {
					args := sql[k+1 : closeParen(sql, k)]
					switch {
					case strings.TrimSpace(stripComments(args)) == "":
						add(strings.ToLower(w) + "()")
					case hasNowLiteral(args):
						add(strings.ToLower(w) + "('now')")
					}
				}
			}
		default:
			i++
		}
	}
	return out
}

// skipSpace is the index of the first non-space byte at or after i.
func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f' || s[i] == '\v') {
		i++
	}
	return i
}

// closeParen is the index of the ")" that closes the "(" at s[open],
// skipping quotes and comments, or len(s) if it never closes.
func closeParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); {
		c := s[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(s, i, c, c)
		case c == '[':
			i = skipQuoted(s, i, '[', ']')
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			if j := strings.Index(s[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(s)
			}
		case c == '(':
			depth++
			i++
		case c == ')':
			depth--
			if depth == 0 {
				return i
			}
			i++
		default:
			i++
		}
	}
	return len(s)
}

// stripComments removes -- and /* */ comments.
func stripComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "--"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "/*"):
			if j := strings.Index(s[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(s)
			}
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// hasNowLiteral reports whether s (a function's arguments) holds the
// string literal 'now', in any case, outside comments.
func hasNowLiteral(s string) bool {
	s = stripComments(s)
	for i := 0; i < len(s); {
		if s[i] != '\'' {
			i++
			continue
		}
		j := skipQuoted(s, i, '\'', '\'') // past the closing quote, or len(s)
		end := j
		if end > i+1 && s[end-1] == '\'' {
			end-- // the closing quote itself
		}
		if strings.EqualFold(strings.ReplaceAll(s[i+1:end], "''", "'"), "now") {
			return true
		}
		i = j
	}
	return false
}
