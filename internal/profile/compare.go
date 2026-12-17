package profile

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// FieldDiff is one changed statistic of a column or table.
type FieldDiff struct {
	Scope string // "rows", or a column name
	Field string
	Left  string
	Right string
}

// TableChange is the comparison result for one table.
type TableChange struct {
	Table  string
	Change string // "same", "changed", "table-only-left", "table-only-right"
	Diffs  []FieldDiff
}

// Comparison is the full result of comparing two profile sets.
type Comparison struct {
	Tables []TableChange
	Counts struct{ Same, Changed, OnlyLeft, OnlyRight int }
	Same   bool
}

// CompareProfiles aligns profiles by table name and columns by name, reporting
// field-level differences. Row count is a table-level field. A column present
// on only one side is reported as a diff on that column ("(absent)"). Encoding
// sentinel counts are compared so a migration that introduces mojibake or
// truncates values is caught even when row counts still match.
func CompareProfiles(left, right []*Profile) *Comparison {
	rep := &Comparison{Same: true}
	lmap := indexByTable(left)
	rmap := indexByTable(right)
	names := map[string]bool{}
	for n := range lmap {
		names[n] = true
	}
	for n := range rmap {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	for _, name := range sorted {
		lo, inL := lmap[name]
		ro, inR := rmap[name]
		tc := TableChange{Table: name}
		switch {
		case inL && !inR:
			tc.Change = "table-only-left"
			rep.Counts.OnlyLeft++
			rep.Same = false
		case !inL && inR:
			tc.Change = "table-only-right"
			rep.Counts.OnlyRight++
			rep.Same = false
		default:
			var diffs []FieldDiff
			if lo.Rows != ro.Rows {
				diffs = append(diffs, FieldDiff{Scope: "(table)", Field: "rows",
					Left: fmt.Sprint(lo.Rows), Right: fmt.Sprint(ro.Rows)})
			}
			lc := indexCols(lo.Columns)
			rc := indexCols(ro.Columns)
			colNames := map[string]bool{}
			for n := range lc {
				colNames[n] = true
			}
			for n := range rc {
				colNames[n] = true
			}
			cn := make([]string, 0, len(colNames))
			for n := range colNames {
				cn = append(cn, n)
			}
			sort.Strings(cn)
			for _, col := range cn {
				diffs = append(diffs, compareColumn(col, lc[col], rc[col])...)
			}
			if len(diffs) == 0 {
				tc.Change = "same"
				rep.Counts.Same++
			} else {
				tc.Change = "changed"
				tc.Diffs = diffs
				rep.Counts.Changed++
				rep.Same = false
			}
		}
		rep.Tables = append(rep.Tables, tc)
	}
	return rep
}

func compareColumn(name string, l, r ColumnProfile) []FieldDiff {
	var diffs []FieldDiff
	add := func(field, lv, rv string) {
		if lv != rv {
			diffs = append(diffs, FieldDiff{Scope: name, Field: field, Left: lv, Right: rv})
		}
	}
	if l.Type == "" && r.Type == "" {
		// Column absent on both sides cannot happen (union of names), but a
		// hand-written profile could; treat as no shared field.
		return diffs
	}
	if l.Type == "" {
		return []FieldDiff{{Scope: name, Field: "column", Left: "(absent)", Right: r.Type}}
	}
	if r.Type == "" {
		return []FieldDiff{{Scope: name, Field: "column", Left: l.Type, Right: "(absent)"}}
	}
	add("type", l.Type, r.Type)
	add("nulls", fmt.Sprint(l.Nulls), fmt.Sprint(r.Nulls))
	add("distinct", fmt.Sprint(l.Distinct), fmt.Sprint(r.Distinct))
	add("min", l.Min, r.Min)
	add("max", l.Max, r.Max)
	add("max_len", fmt.Sprint(l.MaxLen), fmt.Sprint(r.MaxLen))
	add("u_fffd", fmt.Sprint(l.ReplacementChar), fmt.Sprint(r.ReplacementChar))
	add("nul_bytes", fmt.Sprint(l.NULBytes), fmt.Sprint(r.NULBytes))
	add("invalid_utf8", fmt.Sprint(l.InvalidUTF8), fmt.Sprint(r.InvalidUTF8))
	return diffs
}

func indexByTable(ps []*Profile) map[string]*Profile {
	m := make(map[string]*Profile, len(ps))
	for _, p := range ps {
		m[p.Table] = p
	}
	return m
}

func indexCols(cs []ColumnProfile) map[string]ColumnProfile {
	m := make(map[string]ColumnProfile, len(cs))
	for _, c := range cs {
		m[c.Name] = c
	}
	return m
}

// Render writes a human-readable profile comparison report.
func Render(w io.Writer, rep *Comparison, showSame bool) error {
	var b strings.Builder
	b.WriteString("Profile comparison\n")
	fmt.Fprintf(&b, "  changed: %d   table-only-left: %d   table-only-right: %d   same: %d\n",
		rep.Counts.Changed, rep.Counts.OnlyLeft, rep.Counts.OnlyRight, rep.Counts.Same)
	if rep.Same {
		b.WriteString("\n  Profiles match.\n")
	} else {
		b.WriteString("\n  Profiles differ.\n")
	}
	for _, t := range rep.Tables {
		if t.Change == "same" && !showSame {
			continue
		}
		b.WriteString("\n")
		switch t.Change {
		case "table-only-left":
			fmt.Fprintf(&b, "[ONLY LEFT]  table %s\n", t.Table)
		case "table-only-right":
			fmt.Fprintf(&b, "[ONLY RIGHT] table %s\n", t.Table)
		case "same":
			fmt.Fprintf(&b, "[SAME]       table %s\n", t.Table)
		case "changed":
			fmt.Fprintf(&b, "[CHANGED]    table %s\n", t.Table)
			for _, d := range t.Diffs {
				fmt.Fprintf(&b, "    %-16s %-12s left=%q right=%q\n", d.Scope, d.Field, d.Left, d.Right)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
