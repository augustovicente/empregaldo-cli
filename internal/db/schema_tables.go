package db

import "strings"

// Table is one CREATE TABLE of the embedded schema, in DDL order.
type Table struct {
	Name    string   `json:"name"`
	Columns []Column `json:"columns"`
}

// Column is one column of a Table: the declared name, type and the remaining
// constraints exactly as written in the DDL (NOT NULL, DEFAULT, CHECK, …).
type Column struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Constraints string `json:"constraints,omitempty"`
}

// SchemaTables parses the embedded schema.sql into a table/column reference.
// It reads the same DDL `emp schema` prints, so the reference cannot drift
// from the schema.
func SchemaTables() []Table {
	return ParseSchemaTables(SchemaSQL())
}

// ParseSchemaTables extracts every CREATE TABLE IF NOT EXISTS statement from
// ddl and splits its body into columns. Table-level constraints (none in the
// current schema) are skipped. It is deliberately small: the input is our own
// embedded DDL, not arbitrary SQL.
func ParseSchemaTables(ddl string) []Table {
	// Drop full-line comments; keep everything else verbatim.
	var cleaned strings.Builder
	for _, line := range strings.Split(ddl, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		cleaned.WriteString(line)
		cleaned.WriteByte('\n')
	}
	s := cleaned.String()

	const marker = "CREATE TABLE IF NOT EXISTS"
	tables := []Table{}
	for i := 0; ; {
		idx := strings.Index(s[i:], marker)
		if idx < 0 {
			break
		}
		j := i + idx + len(marker)
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		nameStart := j
		for j < len(s) && isIdent(s[j]) {
			j++
		}
		name := s[nameStart:j]
		for j < len(s) && s[j] != '(' {
			j++
		}
		if j >= len(s) {
			break
		}
		body, next, ok := scanParenBody(s, j)
		if !ok {
			break
		}
		t := Table{Name: name, Columns: []Column{}}
		for _, part := range splitTopLevel(body, ',') {
			if col, ok := parseColumn(part); ok {
				t.Columns = append(t.Columns, col)
			}
		}
		tables = append(tables, t)
		i = next
	}
	return tables
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// scanParenBody returns the text inside the parentheses that open at s[start]
// and the index just after the matching ')'. Single-quoted strings are skipped
// (with ” as the escaped quote), so parentheses inside literals don't count.
func scanParenBody(s string, start int) (body string, next int, ok bool) {
	depth := 0
	inQuote := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inQuote {
			switch c {
			case '\'':
				if i+1 < len(s) && s[i+1] == '\'' {
					i++ // escaped quote
					continue
				}
				inQuote = false
			}
			continue
		}
		switch c {
		case '\'':
			inQuote = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[start+1 : i], i + 1, true
			}
		}
	}
	return "", len(s), false
}

// splitTopLevel splits s on sep outside parentheses and quoted strings.
func splitTopLevel(s string, sep byte) []string {
	var parts []string
	depth := 0
	inQuote := false
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inQuote = false
			}
			continue
		}
		switch c {
		case '\'':
			inQuote = true
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if c == sep && depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

// constraintKeywords start the tokens that are not a column type.
var constraintKeywords = map[string]bool{
	"PRIMARY": true, "NOT": true, "NULL": true, "UNIQUE": true, "CHECK": true,
	"DEFAULT": true, "REFERENCES": true, "COLLATE": true, "GENERATED": true,
	"CONSTRAINT": true, "AS": true,
}

// parseColumn turns one comma-separated DDL body part into a Column. It
// returns false for empty parts and table-level constraints.
func parseColumn(part string) (Column, bool) {
	fields := strings.Fields(part)
	if len(fields) == 0 {
		return Column{}, false
	}
	head := strings.ToUpper(fields[0])
	switch head {
	case "PRIMARY", "UNIQUE", "CHECK", "FOREIGN", "CONSTRAINT":
		return Column{}, false
	}
	col := Column{Name: fields[0]}
	rest := fields[1:]
	if len(rest) > 0 && !constraintKeywords[strings.ToUpper(rest[0])] {
		col.Type = strings.ToUpper(rest[0])
		rest = rest[1:]
	}
	col.Constraints = compactSQL(strings.Join(rest, " "))
	return col, true
}

// compactSQL collapses whitespace and tightens parentheses outside quoted
// strings, so a wrapped CHECK becomes one readable line without touching
// literals such as DEFAULT 'hello, world'.
func compactSQL(s string) string {
	joined := strings.Join(strings.Fields(s), " ")
	var b strings.Builder
	inQuote := false
	var prev byte
	for i := 0; i < len(joined); i++ {
		c := joined[i]
		if c == '\'' {
			inQuote = !inQuote
		} else if !inQuote && c == ' ' {
			var next byte
			if i+1 < len(joined) {
				next = joined[i+1]
			}
			if prev == '(' || next == ')' {
				continue
			}
		}
		b.WriteByte(c)
		prev = c
	}
	return b.String()
}
