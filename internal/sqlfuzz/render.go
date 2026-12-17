package sqlfuzz

import (
	"fmt"
	"io"
	"strings"
)

// RenderReport writes a human-readable report: one block per generated
// statement with both sides' timings and a verdict, then a summary. The SQL is
// printed verbatim (it contains synthetic sample values, never real secrets
// from --password), so a reader can reproduce any finding.
func RenderReport(out io.Writer, reports []CaseReport, seed int64) error {
	var b strings.Builder
	fmt.Fprintf(&b, "sqlfuzz: %d statements (seed %d)\n", len(reports), seed)
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')

	diffs := 0
	for _, r := range reports {
		verdict := "SAME"
		if !r.Same {
			verdict = "DIFF"
			diffs++
		}
		fmt.Fprintf(&b, "\n[%02d] %s  left=%.3fms right=%.3fms\n", r.Index, verdict, r.LeftMS, r.RightMS)
		fmt.Fprintf(&b, "  SQL: %s\n", oneLine(r.SQL))
		status := func(res Result) string {
			if res.ErrText != "" {
				return "ERROR: " + res.ErrText
			}
			return fmt.Sprintf("%d cols x %d rows", len(res.Columns), len(res.Rows))
		}
		fmt.Fprintf(&b, "  left:  %s\n", status(r.Left))
		fmt.Fprintf(&b, "  right: %s\n", status(r.Right))
		if r.Diff != nil && r.Left.ErrText == "" && r.Right.ErrText == "" {
			fmt.Fprintf(&b, "  first diff: row=%d col=%d (%s) left=%q right=%q\n",
				r.Diff.Row, r.Diff.Col, r.Diff.Column, r.Diff.Left, r.Diff.Right)
		}
	}

	b.WriteByte('\n')
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')
	fmt.Fprintf(&b, "summary: %d same, %d different, %d total\n", len(reports)-diffs, diffs, len(reports))
	_, err := io.WriteString(out, b.String())
	return err
}

// RenderCompare writes the human-readable difference analysis of a cmp run:
// one line per statement (DIFF/SAME/MISSING with timings), each difference's
// first mismatching cell, optional latency notes, then a summary. showSame
// controls whether matching statements are listed.
func RenderCompare(out io.Writer, res CompareResult, showSame bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "sqlfuzz cmp: %d statements\n", len(res.Entries))
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')

	for _, v := range res.Entries {
		label := "SAME"
		switch {
		case v.MissingSide != "":
			label = "MISSING(" + v.MissingSide + ")"
		case !v.Same:
			label = "DIFF"
		}
		if v.Same && !showSame {
			continue
		}
		fmt.Fprintf(&b, "[%s.%d] %s  left=%.3fms right=%.3fms\n", v.ID, v.Seq, label, v.LeftMS, v.RightMS)
		if !v.Same {
			if v.MissingSide != "" {
				fmt.Fprintf(&b, "  %s: statement present on one side only\n", v.MissingSide)
			} else if v.RowDiff != nil {
				if v.RowDiff.Row > 0 {
					fmt.Fprintf(&b, "  first diff: row=%d col=%d (%s) left=%q right=%q\n",
						v.RowDiff.Row, v.RowDiff.Col, v.RowDiff.Column, v.RowDiff.Left, v.RowDiff.Right)
				} else {
					fmt.Fprintf(&b, "  %s: left=%q right=%q\n",
						v.RowDiff.Column, v.RowDiff.Left, v.RowDiff.Right)
				}
			}
		}
		if v.PerfNote != "" {
			fmt.Fprintf(&b, "  perf: %s (right/left=%.2fx)\n", v.PerfNote, v.LatencyRatio)
		}
	}

	b.WriteByte('\n')
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')
	fmt.Fprintf(&b, "summary: %d same, %d different, %d total\n", res.Same, res.Diff, len(res.Entries))
	_, err := io.WriteString(out, b.String())
	return err
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
