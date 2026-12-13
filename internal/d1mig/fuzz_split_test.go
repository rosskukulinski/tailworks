package d1mig_test

// Fuzz harness for Split, which cuts a tenant's D1 migration file into the
// statements `tw d1 migrations apply` sends as one batch. A statement split
// in the wrong place runs different SQL than the file says, so the oracle
// is a reconstruction: every statement is the file's own text, in order;
// what Split leaves out between them is only separators, whitespace and
// comments (checked by a lexer of its own that knows nothing about quotes
// or trigger bodies, which is exactly where Split must not split); no
// statement is empty, untrimmed or comment-only; and splitting the joined
// statements again gives the same statements.

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/d1mig"
)

// skipFiller consumes whitespace, semicolons and comments from s and
// returns the rest. final allows an unterminated comment to run to the end
// (the end of the file); before a statement a comment must be closed, or
// the statement's text would be inside it.
func skipFiller(s string, final bool) (rest string, ok bool) {
	for s != "" {
		switch {
		case s[0] == ';':
			s = s[1:]
		case strings.HasPrefix(s, "--"):
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				return "", final
			}
			s = s[i+1:]
		case strings.HasPrefix(s, "/*"):
			i := strings.Index(s[2:], "*/")
			if i < 0 {
				return "", final
			}
			s = s[i+4:]
		default:
			r, n := utf8.DecodeRuneInString(s)
			if !unicode.IsSpace(r) {
				return s, true
			}
			s = s[n:]
		}
	}
	return "", true
}

// filler reports whether s is only separators, whitespace and comments.
func filler(s string, final bool) bool {
	rest, ok := skipFiller(s, final)
	return ok && rest == ""
}

// runeBoundary reports whether s starts where a rune of text starts: the
// first rune decodes the same way in both (a lone 0xc2 statement is not the
// lead byte of a U+00A0 the file had before it).
func runeBoundary(text, s string) bool {
	r1, w1 := utf8.DecodeRuneInString(text)
	r2, w2 := utf8.DecodeRuneInString(s)
	return r1 == r2 && w1 == w2
}

// align reports whether out[i:] is the file's own text from pos on, in
// order, with only filler between the statements and after the last one.
// A statement's text can also occur earlier, inside a dropped comment or
// as the comment's opening byte ("/**/;/" has the statement "/"), so a
// candidate that fits locally may leave no alignment for the rest; the
// search backtracks over the candidates, within budget.
func align(sql string, out []string, pos, i int, budget *int) bool {
	if i == len(out) {
		return filler(sql[pos:], true)
	}
	s := out[i]
	for from := pos; ; {
		*budget--
		if *budget < 0 {
			return false
		}
		j := strings.Index(sql[from:], s)
		if j < 0 {
			return false
		}
		at := from + j
		if filler(sql[pos:at], false) && runeBoundary(sql[at:], s) && align(sql, out, at+len(s), i+1, budget) {
			return true
		}
		from = at + 1
	}
}

// hasContent reports whether s has anything but filler in it.
func hasContent(s string) bool {
	rest, _ := skipFiller(s, true)
	return rest != ""
}

func FuzzSplit(f *testing.F) {
	f.Add("-- Migration number: 0001\nCREATE TABLE a (x TEXT DEFAULT 'semi;colon', \"we;ird\" INT, [b;r] INT, `c;d` INT); -- trailing ; comment\n/* block ; comment */ INSERT INTO a (x) VALUES ('it''s; ok');\nCREATE TRIGGER IF NOT EXISTS t AFTER INSERT ON a BEGIN\n  UPDATE a SET x = CASE WHEN x = 'a' THEN 'b'; ELSE x END;\n  INSERT INTO a (x) VALUES ('end;');\nEND;\nCREATE TEMP TRIGGER t2 BEGIN SELECT 1; END\n;\n-- only a comment;\nSELECT 1")
	f.Add("SELECT 1; SELECT 1")
	f.Add("/* SELECT 1 */; SELECT 1")
	f.Add("-- SELECT 1\n; SELECT 1")
	f.Add("SELECT '--;' ; -- c;\nSELECT 2")
	f.Add("CREATE TRIGGER t BEGIN SELECT 1; END; SELECT 2")
	f.Add("CREATE TRIGGER t BEGIN SELECT 1; SELECT 2")
	f.Add("create temp trigger t after insert on a begin update a set x = case when 1 then 'a' else 'b' end; end;\nselect 3")
	f.Add("select [a;b], \"c;d\", `e;f`, 'g''h;'")
	f.Add("/* unterminated ;")
	f.Add("'unterminated ;")
	f.Add("a;;b;;;c")
	f.Add("")
	f.Add(";")
	f.Add("\u00a0SELECT 1\u00a0;\u2028SELECT 2")
	f.Add("SELECT 1 --\n;SELECT 2")
	f.Add("x /*;*/ y; z")
	f.Add("SELECT 1; /* trailing")
	f.Add("BEGIN; SELECT 1; END; CREATE TRIGGER")
	f.Add("\u00a0\xc2") // a no-break space, then a lone lead byte: the statement is the byte
	f.Add("/**/;/")     // the statement "/" also opens the dropped comment
	f.Add("--\n;-")     // the statement "-" also opens the dropped comment
	f.Fuzz(func(t *testing.T, sql string) {
		out := d1mig.Split(sql)
		if len(out) > strings.Count(sql, ";")+1 {
			t.Fatalf("%d statements from %d semicolons", len(out), strings.Count(sql, ";"))
		}
		for i, s := range out {
			if s == "" || s != strings.TrimSpace(s) {
				t.Fatalf("statement %d is empty or untrimmed: %q", i, s)
			}
			if !hasContent(s) {
				t.Fatalf("statement %d is only whitespace and comments: %q", i, s)
			}
		}
		budget := 100000
		if !align(sql, out, 0, 0, &budget) {
			if budget < 0 {
				t.Logf("alignment gave up on %q", sql)
				return
			}
			t.Fatalf("the statements are not the file's text in order with only separators, whitespace and comments between them:\nfile: %q\nstatements: %q", sql, out)
		}
		if again := d1mig.Split(strings.Join(out, "\n;\n")); !slices.Equal(again, out) {
			t.Fatalf("Split is not idempotent:\n%q\n%q", out, again)
		}
	})
}
