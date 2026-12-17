package compare

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// Render writes a plain-text diff report. By default it lists only fields
// that differ; with showSame it also lists the matching fields. Fields are
// grouped by level (Diff, Word, then Same so real problems surface first),
// then a one-line summary. The layout follows the repository's table renderer:
// two spaces between columns, values aligned by rune width.
func Render(w io.Writer, rep Report, showSame bool) error {
	var b strings.Builder

	fmt.Fprintf(&b, "compare %s/%s  vs  %s/%s\n",
		rep.Left.Engine, qualified(rep.Left.Schema, rep.Left.Name),
		rep.Right.Engine, qualified(rep.Right.Schema, rep.Right.Name))
	b.WriteString("\n")

	fields := append([]Field(nil), rep.Fields...)
	if showSame {
		fields = append(fields, rep.SameFields...)
	}
	if len(fields) == 0 {
		b.WriteString("No differences.\n")
	} else {
		sort.SliceStable(fields, func(i, j int) bool {
			if fields[i].Level != fields[j].Level {
				return fields[i].Level > fields[j].Level // Diff(2) before Word(1)
			}
			if fields[i].Kind != fields[j].Kind {
				return fields[i].Kind < fields[j].Kind
			}
			if fields[i].Ref != fields[j].Ref {
				return strings.ToLower(fields[i].Ref) < strings.ToLower(fields[j].Ref)
			}
			return fields[i].Attr < fields[j].Attr
		})

		type line [5]string // level, object, name, attribute, left vs right
		lines := make([]line, 0, len(fields))
		width := [5]int{}
		for i, v := range [5]string{"LEVEL", "OBJECT", "NAME", "ATTRIBUTE", "LEFT  vs  RIGHT"} {
			width[i] = len([]rune(v))
		}
		for _, f := range fields {
			l := line{
				strings.ToUpper(f.Level.String()), f.Kind, f.Ref, f.Attr,
				f.Left + "  vs  " + f.Right,
			}
			for i, v := range l {
				if n := len([]rune(v)); n > width[i] {
					width[i] = n
				}
			}
			lines = append(lines, l)
		}
		writeRow(&b, width, line{"LEVEL", "OBJECT", "NAME", "ATTRIBUTE", "LEFT  vs  RIGHT"})
		var sep line
		for i, n := range width {
			sep[i] = strings.Repeat("-", n)
		}
		writeRow(&b, width, sep)
		for _, l := range lines {
			writeRow(&b, width, l)
		}
	}

	if rep.Data != nil {
		renderData(&b, *rep.Data)
	}

	fmt.Fprintf(&b, "\nSummary: %d same, %d word, %d diff.",
		rep.Counts.Same, rep.Counts.Word, rep.Counts.Diff)
	if rep.Same {
		b.WriteString("  Tables are structurally identical (strict).")
	} else {
		b.WriteString("  Tables differ.")
	}
	if rep.Data != nil {
		if rep.Data.Same {
			b.WriteString("  Data digests match.")
		} else {
			b.WriteString("  Data digests differ.")
		}
	}
	b.WriteString("\n")

	_, err := io.WriteString(w, b.String())
	return err
}

// RenderData writes a data-only digest report for `compare data`. It reuses
// renderData's block so the layout matches the data section of the combined
// `compare --data` report, but omits the structural field table and its
// summary: a data-only run never claims anything about structure. The verdict
// line is the only summary, mirroring "Data digests match/differ." in Render.
func RenderData(w io.Writer, left, right Table, d DataComparison) error {
	var b strings.Builder
	fmt.Fprintf(&b, "compare data %s/%s  vs  %s/%s\n",
		left.Engine, qualified(left.Schema, left.Name),
		right.Engine, qualified(right.Schema, right.Name))
	renderData(&b, d)
	if d.Same {
		b.WriteString("\nData digests match.\n")
	} else {
		b.WriteString("\nData digests differ.\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// renderData appends the full-table digest block. The digest is
// order-independent, so the report prints rows and fingerprint for each side
// and lets the reader see a count-only difference at a glance. No header row:
// the two lines are self-labelling and the block is separated by a blank line.
func renderData(b *strings.Builder, d DataComparison) {
	b.WriteString("\nData digest (full table, order-independent):\n")
	fmt.Fprintf(b, "  left:   %d rows, %s\n", d.Left.Rows, d.Left.Digest)
	fmt.Fprintf(b, "  right:  %d rows, %s\n", d.Right.Rows, d.Right.Digest)
	verdict := "MATCH"
	if !d.Same {
		verdict = "DIFFER"
	}
	fmt.Fprintf(b, "  result: %s (%d shared columns)\n", verdict, len(d.Cols))
}

func writeRow(b *strings.Builder, width [5]int, cells [5]string) {
	for i, c := range cells {
		if i > 0 {
			b.WriteString("  ")
		}
		b.WriteString(c)
		if pad := width[i] - len([]rune(c)); pad > 0 && i < 4 {
			b.WriteString(strings.Repeat(" ", pad))
		}
	}
	b.WriteString("\n")
}

func qualified(schema, name string) string {
	if schema == "" {
		return name
	}
	return schema + "." + name
}
