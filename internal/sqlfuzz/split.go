package sqlfuzz

import "strings"

// SplitSQLStatements splits a file that holds several SQL statements into
// individual statements for `sqlfuzz run --multi-statement`.
//
// Boundary rule ("line-position semicolon + newline"): a statement ends at a
// semicolon that sits at the end of a line — trailing spaces/tabs, a line
// comment (`-- ...` / `#...`) and the newline are allowed after it. A semicolon
// inside a quoted string, a quoted identifier, a line comment or a block
// comment (`/* */`) does NOT end a statement. This is deliberately simpler
// than a full SQL lexer: the daily-SQL workflow writes one statement per line
// ending in `;`, and CREATE PROCEDURE / DELIMITER blocks are out of scope.
//
// Leading comment-only lines are stripped from each statement. Blank lines,
// empty statements and comment-only fragments are dropped. A final statement
// without a trailing semicolon (EOF) is still returned. The trailing semicolon
// itself is removed so the driver receives one clean statement.
func SplitSQLStatements(text string) []string {
	var out []string
	var buf []string
	var quote byte // 0, '\'', '"' or '`'
	inBlock := false

	flush := func() {
		stmt := stripLeadingComments(strings.TrimSpace(strings.Join(buf, "\n")))
		if stmt != "" {
			out = append(out, stmt)
		}
		buf = buf[:0]
	}

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSuffix(raw, "\r")

		// Find the last free-state semicolon; everything after it on the line
		// must be blank or a line comment for it to be a boundary.
		lastSemi := -1
		lineCommented := false
		for i := 0; i < len(line); i++ {
			c := line[i]
			if lineCommented {
				break
			}
			if inBlock {
				if c == '*' && i+1 < len(line) && line[i+1] == '/' {
					inBlock = false
					i++
				}
				continue
			}
			if quote != 0 {
				if c == '\\' && quote != '`' {
					i++ // skip the escaped byte
					continue
				}
				if c == quote {
					if i+1 < len(line) && line[i+1] == quote {
						i++ // doubled quote escape
					} else {
						quote = 0
					}
				}
				continue
			}
			if c == '-' && i+1 < len(line) && line[i+1] == '-' &&
				(i+2 >= len(line) || isSpaceByte(line[i+2])) {
				lineCommented = true
				break
			}
			if c == '#' {
				lineCommented = true
				break
			}
			if c == '/' && i+1 < len(line) && line[i+1] == '*' {
				inBlock = true
				i++
				continue
			}
			if c == '\'' || c == '"' || c == '`' {
				quote = c
				continue
			}
			if c == ';' {
				lastSemi = i
			}
		}

		if lastSemi >= 0 {
			rest := strings.TrimSpace(line[lastSemi+1:])
			if rest == "" || strings.HasPrefix(rest, "--") || strings.HasPrefix(rest, "#") {
				// Append only the part before the semicolon, then flush.
				buf = append(buf, line[:lastSemi])
				flush()
				continue
			}
		}
		buf = append(buf, line)
	}

	flush() // trailing statement without a final newline/semicolon
	return out
}

func isSpaceByte(c byte) bool { return c == ' ' || c == '\t' }

// stripLeadingComments removes leading blank lines and comment-only lines
// (`--`, `#`, and whole `/* */` blocks) so a trailing comment does not become a
// phantom statement or pollute the next one.
func stripLeadingComments(s string) string {
	lines := strings.Split(s, "\n")
	i := 0
	inBlock := false
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if inBlock {
			if idx := strings.Index(t, "*/"); idx >= 0 {
				inBlock = false
				rest := strings.TrimSpace(t[idx+2:])
				if rest == "" {
					i++
				} else {
					lines[i] = rest
					break
				}
			} else {
				i++
			}
			continue
		}
		if t == "" {
			i++
			continue
		}
		if strings.HasPrefix(t, "--") || strings.HasPrefix(t, "#") {
			i++
			continue
		}
		if strings.HasPrefix(t, "/*") {
			if idx := strings.Index(t, "*/"); idx >= 0 {
				rest := strings.TrimSpace(t[idx+2:])
				if rest == "" {
					i++
					continue
				}
				lines[i] = rest
				break
			}
			inBlock = true
			i++
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines[i:], "\n"))
}
