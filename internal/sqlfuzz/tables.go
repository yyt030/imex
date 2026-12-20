package sqlfuzz

import (
	"regexp"
	"strings"
)

// tableRefRE matches "FROM <name>", "JOIN <name>", "UPDATE <name>" and
// "INTO <name>", capturing the first token after the keyword. Subquery
// openings like "FROM (" are excluded because "(" is not in the token class,
// so the inner "FROM orders" is still captured on its own.
var tableRefRE = regexp.MustCompile(`(?i)\b(?:from|join|update|into)\s+([^\s,;()]+)`)

// reservedTableTokens are keywords that can follow FROM/UPDATE but are not
// real tables worth sampling.
var reservedTableTokens = map[string]bool{"dual": true}

// ExtractSampleTables returns the table names referenced by a mapper's
// statement bodies (SELECT and DML) and reusable <sql> fragments, in
// first-seen order (case preserved, schema qualifier dropped). sqlfuzz
// generate uses it to infer --sample-table from the XML itself: the sampler is
// keyed by bare column name, so any table supplying the needed columns can fill
// #{}/${} with realistic values. Explicit --sample-table still wins at the caller.
// The DML paths ("UPDATE t", "INTO t") are already covered by tableRefRE.
//
// Dynamic table names (FROM ${t}) are split into substitution nodes by
// ParseMapper and never appear in text nodes, so they are naturally skipped;
// the caller must then fall back to an explicit --sample-table.
func ExtractSampleTables(m *Mapper) []string {
	if m == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(text string) {
		for _, raw := range tableRefRE.FindAllStringSubmatch(stripSQLComments(text), -1) {
			name := cleanTableToken(raw[1])
			if name == "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			out = append(out, name)
		}
	}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == "text" {
			add(n.Text)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, st := range m.Statements {
		if st != nil {
			walk(st.Root)
		}
	}
	for _, frag := range m.Refs {
		walk(frag)
	}
	return out
}

// cleanTableToken turns a SQL token following FROM/JOIN into a bare table name
// suitable for QuoteIdent + "SELECT * FROM <name>". It drops a schema
// qualifier, unquotes MySQL backticks, ANSI double quotes and SQL Server
// brackets, and rejects non-table tokens (DUAL, string literals, openings).
func cleanTableToken(tok string) string {
	tok = strings.TrimRight(strings.TrimSpace(tok), ",;)")
	if i := strings.LastIndexByte(tok, '.'); i >= 0 {
		tok = tok[i+1:]
	}
	if len(tok) >= 2 {
		switch {
		case tok[0] == '`' && tok[len(tok)-1] == '`',
			tok[0] == '"' && tok[len(tok)-1] == '"',
			tok[0] == '[' && tok[len(tok)-1] == ']':
			tok = tok[1 : len(tok)-1]
		}
	}
	if tok == "" {
		return ""
	}
	c := tok[0]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
		return ""
	}
	if reservedTableTokens[strings.ToLower(tok)] {
		return ""
	}
	return tok
}

// stripSQLComments removes -- line comments and /* block */ comments from a
// SQL fragment, leaving string literals and identifiers untouched, so a
// commented-out "FROM fake" cannot be mistaken for a real table.
func stripSQLComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inLine, inBlock, inStr := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inLine {
			if c == '\n' {
				inLine = false
				b.WriteByte(c)
			}
			continue
		}
		if inBlock {
			if c == '*' && i+1 < len(s) && s[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		if inStr {
			b.WriteByte(c)
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					b.WriteByte(s[i])
				} else {
					inStr = false
				}
			}
			continue
		}
		switch {
		case c == '\'':
			inStr = true
			b.WriteByte(c)
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			inLine = true
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			inBlock = true
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
