package textnorm

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzTextNormAndQuery(f *testing.F) {
	seeds := []string{
		"",
		"   \t\r\n  ",
		"hello   world",
		"hello\r\n\r\nworld",
		"hello\u200Bworld\uFEFF",
		"AND OR NOT NEAR *",
		`"quoted" term (paren) foo:bar^2`,
		"\uFFFD",
		string([]byte{0xff, 0xfe, 0xfd}),
		`100% _under_ \slash\`,
		"alpha\n beta \ngamma",
		"--- *** ???",
		"caf\u00e9\u200D\u2060\u00A0test",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 16*1024 {
			return
		}
		normalized := Normalize(input)

		// Normalize must always return valid UTF-8.
		if !utf8.ValidString(normalized) {
			t.Fatalf("Normalize(%q) produced invalid UTF-8: %q", input, normalized)
		}

		// Idempotency: Normalize(Normalize(x)) == Normalize(x).
		if again := Normalize(normalized); again != normalized {
			t.Fatalf("Normalize is not idempotent: Normalize(%q)=%q, second=%q", input, normalized, again)
		}

		// Canonical whitespace and zero-width exclusion invariants.
		if strings.TrimSpace(normalized) != normalized {
			t.Fatalf("Normalize(%q) = %q has leading or trailing whitespace", input, normalized)
		}
		var prevSpace bool
		for _, r := range normalized {
			if r == '\r' || r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\u2060' || r == '\uFEFF' {
				t.Fatalf("Normalize(%q) = %q retained forbidden rune %U", input, normalized, r)
			}
			isSpace := unicode.IsSpace(r)
			if isSpace {
				if r != ' ' && r != '\n' {
					t.Fatalf("Normalize(%q) = %q retained non-canonical space rune %U", input, normalized, r)
				}
				if prevSpace {
					t.Fatalf("Normalize(%q) = %q contains consecutive whitespace", input, normalized)
				}
			}
			prevSpace = isSpace
		}

		// SearchTerms partition completeness.
		words, literals := SearchTerms(input)
		fields := strings.Fields(normalized)
		if len(words)+len(literals) != len(fields) {
			t.Fatalf("SearchTerms(%q) partition mismatch: words=%d literals=%d fields=%d", input, len(words), len(literals), len(fields))
		}
		for _, w := range words {
			if !hasLetterOrDigit(w) {
				t.Fatalf("SearchTerms(%q) put non-alphanumeric %q in wordTerms", input, w)
			}
		}
		for _, lit := range literals {
			if hasLetterOrDigit(lit) {
				t.Fatalf("SearchTerms(%q) put alphanumeric %q in literalTerms", input, lit)
			}
		}

		// FTS5Query must quote every non-empty term with balanced doubled quotes.
		fts := FTS5Query(words)
		if len(words) == 0 && fts != "" {
			t.Fatalf("FTS5Query(empty) = %q, want empty", fts)
		}
		if fts != "" {
			if !strings.HasPrefix(fts, `"`) || !strings.HasSuffix(fts, `"`) {
				t.Fatalf("FTS5Query(%v) = %q is not quote-delimited", words, fts)
			}
			if strings.Count(fts, `"`)%2 != 0 {
				t.Fatalf("FTS5Query(%v) = %q has unbalanced quotes", words, fts)
			}
		}

		// EscapeLike invariants: never empties non-empty input, valid UTF-8,
		// and never leaves an unescaped LIKE wildcard or dangling backslash.
		escaped := EscapeLike(input)
		if !utf8.ValidString(escaped) {
			t.Fatalf("EscapeLike(%q) produced invalid UTF-8", input)
		}
		if input != "" && escaped == "" {
			t.Fatalf("EscapeLike(%q) collapsed non-empty input to empty string", input)
		}
		var esc bool
		for _, r := range escaped {
			if esc {
				esc = false
				continue
			}
			switch r {
			case '\\':
				esc = true
			case '%', '_':
				t.Fatalf("EscapeLike(%q) = %q contains unescaped wildcard %q", input, escaped, r)
			}
		}
		if esc {
			t.Fatalf("EscapeLike(%q) = %q ends with dangling escape backslash", input, escaped)
		}
	})
}
