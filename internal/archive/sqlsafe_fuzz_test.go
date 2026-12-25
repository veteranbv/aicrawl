package archive

import (
	"testing"
)

func FuzzValidateReadOnlySQL(f *testing.F) {
	seeds := []string{
		"select count(*) from messages",
		"select 'delete from messages' as text",
		"select ';' as semicolon",
		"with x as (select 1) select * from x",
		"with x as (select 'update messages') select * from x",
		"pragma user_version",
		"/* leading comment */ PRAGMA\tuser_version",
		"pragma table_info(messages)",
		"pragma table_info('messages')",
		"pragma integrity_check(10)",
		"pragma foreign_key_check",
		"pragma table_info(messages) pragma writable_schema(1)",
		"pragma table_info(messages) (other)",
		"pragma table_info(messages) extra",
		"pragma table_info('')",
		"pragma table_info()",
		"pragma user_version = 99",
		"pragma user_version(99)",
		"pragma writable_schema = 1",
		"select replace(text, 'a', 'b') from messages",
		"with x as (select 1) replace into providers select 'x', 'x', 'x'",
		"delete from messages",
		"with deleted as (delete from messages returning *) select * from deleted",
		"with x as (select 1) delete/**/from messages",
		"with x as (select 1) values (1)",
		"select 1; select 2",
		"select 1; drop table messages",
		"select 1 /* unterminated",
		"select 'unterminated",
		"select [unterminated",
		"select (1",
		"select 1)",
		"",
		"   ;  ",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > 16*1024 {
			return
		}
		validated, err := ValidateReadOnlySQL(query)
		// Determinism: calling twice must produce identical verdict.
		validated2, err2 := ValidateReadOnlySQL(query)
		if (err == nil) != (err2 == nil) || validated != validated2 {
			t.Fatalf("non-deterministic ValidateReadOnlySQL(%q): (%q, %v) vs (%q, %v)", query, validated, err, validated2, err2)
		}
		if err != nil {
			return
		}

		// Idempotency: any accepted query must remain accepted unchanged.
		revalidated, err := ValidateReadOnlySQL(validated)
		if err != nil || revalidated != validated {
			t.Fatalf("ValidateReadOnlySQL not idempotent on %q -> %q: (%q, %v)", query, validated, revalidated, err)
		}

		// Structural invariants on accepted queries.
		tokens, err := sqlTokens(validated)
		if err != nil || len(tokens) == 0 {
			t.Fatalf("accepted query %q failed tokenization: tokens=%v err=%v", validated, tokens, err)
		}
		if tokens[0].kind != sqlTokenIdent {
			t.Fatalf("accepted query %q does not start with identifier token: %+v", validated, tokens[0])
		}
		switch tokens[0].text {
		case "select":
		case "with":
			if !withHasTopLevelSelect(tokens) {
				t.Fatalf("accepted WITH query %q lacks top-level SELECT", validated)
			}
		case "pragma":
			if len(tokens) != 2 && len(tokens) != 5 {
				t.Fatalf("accepted PRAGMA query %q has unexpected token count %d: %+v", validated, len(tokens), tokens)
			}
			for _, tok := range tokens {
				if tok.text == "=" {
					t.Fatalf("accepted PRAGMA query %q contains assignment token", validated)
				}
			}
		default:
			t.Fatalf("accepted query %q starts with disallowed keyword %q", validated, tokens[0].text)
		}

		// Independent write/DDL keyword oracle: accepted queries must never contain
		// mutating or schema-altering SQL keywords or a secondary PRAGMA token.
		forbiddenKeywords := map[string]bool{
			"insert": true, "update": true, "delete": true, "replace": true,
			"create": true, "drop": true, "alter": true, "vacuum": true,
			"attach": true, "detach": true, "reindex": true, "analyze": true,
		}
		for i, tok := range tokens {
			if tok.kind != sqlTokenIdent {
				continue
			}
			if tok.text == "replace" && i+1 < len(tokens) && tokens[i+1].kind == sqlTokenLParen {
				continue
			}
			if forbiddenKeywords[tok.text] {
				t.Fatalf("accepted query %q contains forbidden keyword %q", validated, tok.text)
			}
			if i > 0 && tok.text == "pragma" {
				t.Fatalf("accepted query %q contains secondary PRAGMA token", validated)
			}
		}

		// Monotonicity: appending a second statement must always be rejected.
		if _, err := ValidateReadOnlySQL(validated + "\n; DROP TABLE messages"); err == nil {
			t.Fatalf("ValidateReadOnlySQL accepted stacked statement after %q", validated)
		}

		// If the accepted query is not ending inside a line comment, appending a
		// write keyword on a new line with a semicolon must be rejected, and
		// appending a second PRAGMA must also be rejected.
		if _, err := ValidateReadOnlySQL(validated + "\n; SELECT 1"); err == nil {
			t.Fatalf("ValidateReadOnlySQL accepted multi-statement tail after %q", validated)
		}
		if tokens[0].text == "pragma" {
			if _, err := ValidateReadOnlySQL(validated + "\nPRAGMA writable_schema(1)"); err == nil {
				t.Fatalf("ValidateReadOnlySQL accepted chained PRAGMA after %q", validated)
			}
		}
	})
}
