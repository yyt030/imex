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
		fmt.Fprintf(&b, "\n[%02d] %s  left=%sms right=%sms\n", r.Index, verdict, formatMs3(r.LeftMS), formatMs3(r.RightMS))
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
	fmt.Fprintf(&b, "sqlfuzz compare：共 %d 条语句\n", len(res.Entries))
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')

	for _, v := range res.Entries {
		label := "相同"
		switch {
		case v.MissingSide != "":
			label = "缺失(" + localizeSide(v.MissingSide) + ")"
		case !v.Same:
			label = "差异"
		}
		if v.Same && !showSame {
			continue
		}
		affected := ""
		if v.Kind.IsDML() {
			affected = fmt.Sprintf("  影响行数 左=%s 右=%s", fmtAffected(v.LeftRowsAffected), fmtAffected(v.RightRowsAffected))
		}
		fmt.Fprintf(&b, "[%s.%d] %s  左=%s毫秒 右=%s毫秒%s\n", v.ID, v.Seq, label, formatMs3(v.LeftMS), formatMs3(v.RightMS), affected)
		if !v.Same {
			if kind := v.DiffKind.Label(); kind != "" {
				fmt.Fprintf(&b, "  差异归因：%s\n", kind)
			}
			if v.MissingSide != "" {
				fmt.Fprintf(&b, "  %s：语句仅存在于一侧\n", localizeSide(v.MissingSide))
			} else if v.RowDiff != nil {
				if v.RowDiff.Row > 0 {
					fmt.Fprintf(&b, "  首个差异：行=%d 列=%d（%s）左=%q 右=%q\n",
						v.RowDiff.Row, v.RowDiff.Col, v.RowDiff.Column, v.RowDiff.Left, v.RowDiff.Right)
				} else {
					fmt.Fprintf(&b, "  %s：左=%q 右=%q\n",
						v.RowDiff.Column, v.RowDiff.Left, v.RowDiff.Right)
				}
			}
		}
		if v.PerfNote != "" {
			fmt.Fprintf(&b, "  性能：%s（右/左=%.2f 倍）\n", v.PerfNote, v.LatencyRatio)
		}
	}

	b.WriteByte('\n')
	b.WriteString(strings.Repeat("=", 72))
	b.WriteByte('\n')
	fmt.Fprintf(&b, "汇总：%d 相同，%d 差异，共 %d 条\n", res.Same, res.Diff, len(res.Entries))
	if res.Diff > 0 && len(res.DiffKinds) > 0 {
		// Stable order so the summary is reproducible across runs.
		order := []DiffKind{
			DiffKindMissing, DiffKindOneSidedErr, DiffKindStatus, DiffKindRowsAffected,
			DiffKindRowCount, DiffKindColumnCount, DiffKindHeader, DiffKindRowOrder, DiffKindCellValue, DiffKindDigest,
		}
		var parts []string
		for _, k := range order {
			if n := res.DiffKinds[k]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s=%d", k.Label(), n))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "差异归因：%s\n", strings.Join(parts, "，"))
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// localizeSide maps the canonical left/right side names to Chinese for the
// cmp report and CSV performance report. Unknown values pass through unchanged.
func localizeSide(side string) string {
	switch side {
	case "left":
		return "左"
	case "right":
		return "右"
	default:
		return side
	}
}

func cnBool(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
