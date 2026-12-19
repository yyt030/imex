package compare

import (
	"strings"
	"unicode"
)

// DefinitionText is one side's DDL definition, already split into normalised
// lines. Engine/Schema/Name are the object identity printed in the report; the
// raw server text is intentionally not kept — comparison and rendering work on
// the normalised form only, so both sides are treated identically.
type DefinitionText struct {
	Engine string
	Schema string
	Name   string
	Lines  []string
}

// DefinitionLine is one aligned line of the two definitions. Seq is 1-based.
// Left==Right means Same; an empty side is rendered as "(absent)".
type DefinitionLine struct {
	Seq   int
	Left  string
	Right string
	Level Level
}

// DefinitionComparison is the outcome of comparing two object definitions.
// It carries only the differing lines in Lines (the matching ones are kept in
// SameLines for --show-same), mirroring Report's Fields/SameFields split.
type DefinitionComparison struct {
	Kind      string // "view", "procedure", ...
	Left      DefinitionText
	Right     DefinitionText
	Lines     []DefinitionLine // Word/Diff rows (here only Diff)
	SameLines []DefinitionLine // Same rows, shown only with --show-same
	Same      bool
	Counts    struct {
		Same int
		Diff int
	}
}

// NormaliseDefinitionLines turns a server's DDL definition text into the
// comparable line sequence. The rules are deliberately text-level, because the
// non-table kinds this comparison covers have no typed catalogue structure:
//
//   - each physical line is trimmed;
//   - runs of whitespace inside a line collapse to one space;
//   - a trailing semicolon is removed from each line (servers disagree on
//     whether SHOW CREATE ends its clauses with one);
//   - empty lines and whole-line SQL comments (-- or /* ... */) are dropped;
//   - the whole text is lower-cased, so keyword and identifier capitalisation
//     does not produce a false difference.
//
// The result is ordered: line N on the left is compared with line N on the
// right, exactly like sqlfuzz compare compares result rows in order. This is a
// fuzz-grade equality test, not a semantic DDL parser — a string literal's
// case is folded too, which is documented in the help text. An object whose
// engine reformats whitespace or keyword case between two runs still matches;
// a genuinely different statement body does not.
func NormaliseDefinitionLines(text string) []string {
	out := make([]string, 0, 16)
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || isWholeLineComment(line) {
			continue
		}
		line = strings.TrimSuffix(line, ";")
		line = strings.TrimRight(line, " \t")
		line = collapseWhitespace(line)
		if line == "" {
			continue
		}
		out = append(out, strings.ToLower(line))
	}
	return out
}

// isWholeLineComment reports whether a trimmed line is a SQL comment with no
// code on it. Block comments that open and close on the same line are covered;
// multi-line block comments are not stripped (their interior lines are kept),
// which is safe because both sides would keep them identically.
func isWholeLineComment(line string) bool {
	if strings.HasPrefix(line, "--") || strings.HasPrefix(line, "#") {
		return true
	}
	if strings.HasPrefix(line, "/*") && strings.HasSuffix(line, "*/") {
		return true
	}
	return false
}

// collapseWhitespace folds every run of Unicode whitespace into a single ASCII
// space. Definitions arriving from different engines use tabs, CRLF and runs
// of spaces interchangeably; all three must normalise to the same token gap.
func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// CompareDefinition aligns two normalised line sequences by position and
// grades each row Same or Diff. A missing line on either side is a Diff with
// "(absent)" as its value, so a one-line difference never collapses the rows
// after it. Same is true only when both sequences have equal length and every
// aligned pair is equal.
func CompareDefinition(kind string, left, right DefinitionText) DefinitionComparison {
	rep := DefinitionComparison{Kind: kind, Left: left, Right: right, Same: true}
	n := len(left.Lines)
	if len(right.Lines) > n {
		n = len(right.Lines)
	}
	for i := 0; i < n; i++ {
		var l, r string
		if i < len(left.Lines) {
			l = left.Lines[i]
		} else {
			l = ""
		}
		if i < len(right.Lines) {
			r = right.Lines[i]
		} else {
			r = ""
		}
		row := DefinitionLine{Seq: i + 1, Left: l, Right: r, Level: Same}
		if l != r {
			row.Level = Diff
			rep.Same = false
			rep.Counts.Diff++
			rep.Lines = append(rep.Lines, row)
		} else {
			rep.Counts.Same++
			rep.SameLines = append(rep.SameLines, row)
		}
	}
	return rep
}
