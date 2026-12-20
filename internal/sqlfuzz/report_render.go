package sqlfuzz

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/imex/internal/xlsx"
)

// RenderReportOptions controls report rendering.
type RenderReportOptions struct {
	XLSXPath     string      // output .xlsx path; empty skips Excel
	MarkdownPath string      // output .md path; empty skips Markdown
	EnvNote      string      // one-line environment note under the title (optional)
	MethodLines  [][2]string // "环境与方法" sheet rows (optional)
}

// RenderUnifiedReport writes the collected data to Excel and/or Markdown
// according to opts. It is a pure serialisation of ReportData. Named distinctly
// from the existing RenderReport (which renders a run report to text).
func RenderUnifiedReport(data *ReportData, opts RenderReportOptions) error {
	if strings.TrimSpace(opts.XLSXPath) != "" {
		if err := renderXLSX(data, opts); err != nil {
			return fmt.Errorf("write Excel report: %w", err)
		}
	}
	if strings.TrimSpace(opts.MarkdownPath) != "" {
		if err := renderMarkdown(data, opts); err != nil {
			return fmt.Errorf("write Markdown report: %w", err)
		}
	}
	return nil
}

func renderXLSX(data *ReportData, opts RenderReportOptions) error {
	if err := os.MkdirAll(filepath.Dir(opts.XLSXPath), 0755); err != nil {
		return err
	}

	// ---- Sheet 1: 总览 ----
	var rows [][]xlsx.Cell
	rows = append(rows, []xlsx.Cell{{Value: data.Title, Style: xlsx.StyleTitle}})
	if opts.EnvNote != "" {
		rows = append(rows, []xlsx.Cell{{Value: opts.EnvNote, Style: xlsx.StyleSubtitle}})
	}
	rows = append(rows, nil) // blank row
	overviewHeaders := []string{
		"XML 文件", "场景", "动态标签", "select数", "gen形态数", "左run语句", "右run语句",
		"cmp相同", "cmp差异", "cmp总数", "退出码", "左均毫秒", "右均毫秒", "平均耗时比", "标记偏慢", "结果相同行",
		"差异:行数", "差异:列数", "差异:列名", "差异:行序", "差异:值", "差异:缺失", "差异:报错", "差异:摘要", "差异:影响行数",
	}
	rows = append(rows, headerCells(overviewHeaders))
	headerRow := len(rows) // 1-based row number of the header
	for _, s := range data.Summary {
		diffStyle := xlsx.StyleGreenRight
		if s.CmpDiff > 0 {
			diffStyle = xlsx.StyleRedRight
		}
		rows = append(rows, []xlsx.Cell{
			{Value: s.XML, Style: xlsx.StyleCellWrap},
			{Value: s.Scene, Style: xlsx.StyleCellWrap},
			{Value: s.Tags, Style: xlsx.StyleCellWrap},
			{Value: s.Selects, Style: xlsx.StyleCellRight},
			{Value: s.Shapes, Style: xlsx.StyleCellRight},
			{Value: s.LeftCases, Style: xlsx.StyleCellRight},
			{Value: s.RightCases, Style: xlsx.StyleCellRight},
			{Value: s.CmpSame, Style: xlsx.StyleCellRight},
			{Value: s.CmpDiff, Style: diffStyle},
			{Value: s.CmpTotal, Style: xlsx.StyleCellRight},
			{Value: s.ExitCode, Style: xlsx.StyleCellRight},
			{Value: roundMs3(s.LeftAvgMS), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(s.RightAvgMS), Style: xlsx.StyleNum3Right},
			{Value: round2(s.RatioAvg), Style: xlsx.StyleNum2Right},
			{Value: s.FlaggedSlower, Style: xlsx.StyleCellRight},
			{Value: s.ResultSameRows, Style: xlsx.StyleCellRight},
			{Value: s.DiffRowCount, Style: xlsx.StyleCellRight},
			{Value: s.DiffColumnCount, Style: xlsx.StyleCellRight},
			{Value: s.DiffHeader, Style: xlsx.StyleCellRight},
			{Value: s.DiffRowOrder, Style: xlsx.StyleCellRight},
			{Value: s.DiffCellValue, Style: xlsx.StyleCellRight},
			{Value: s.DiffMissing, Style: xlsx.StyleCellRight},
			{Value: s.DiffError, Style: xlsx.StyleCellRight},
			{Value: s.DiffDigest, Style: xlsx.StyleCellRight},
			{Value: s.DiffRowsAffected, Style: xlsx.StyleCellRight},
		})
	}
	// totals row
	totals := map[string]int{}
	for _, s := range data.Summary {
		totals["selects"] += s.Selects
		totals["shapes"] += s.Shapes
		totals["left"] += s.LeftCases
		totals["right"] += s.RightCases
		totals["same"] += s.CmpSame
		totals["diff"] += s.CmpDiff
		totals["total"] += s.CmpTotal
		totals["sameRows"] += s.ResultSameRows
	}
	tr := []xlsx.Cell{{Value: "合计", Style: xlsx.StyleTotal}}
	tr = append(tr, xlsx.Cell{}, xlsx.Cell{}) // 场景/动态标签 blank
	tr = append(tr,
		cellT(totals["selects"]), cellT(totals["shapes"]), cellT(totals["left"]), cellT(totals["right"]),
		cellT(totals["same"]), cellT(totals["diff"]), cellT(totals["total"]), cellT(0),
		cellT(0), cellT(0), cellT(0), cellT(0), cellT(totals["sameRows"]),
	)
	// P2: total row for the eight difference-cause columns.
	kindTotals := []int{
		data.DiffKinds[DiffKindRowCount], data.DiffKinds[DiffKindColumnCount],
		data.DiffKinds[DiffKindHeader], data.DiffKinds[DiffKindRowOrder],
		data.DiffKinds[DiffKindCellValue], data.DiffKinds[DiffKindMissing],
		data.DiffKinds[DiffKindOneSidedErr] + data.DiffKinds[DiffKindStatus], data.DiffKinds[DiffKindDigest],
		data.DiffKinds[DiffKindRowsAffected],
	}
	for _, v := range kindTotals {
		tr = append(tr, cellT(v))
	}
	rows = append(rows, tr)

	lastRow := len(rows)
	s1 := xlsx.Sheet{
		Name:      "总览",
		Rows:      rows,
		ColWidths: []float64{17, 14, 34, 10, 11, 11, 11, 10, 10, 10, 9, 11, 11, 11, 11, 12, 11, 11, 11, 11, 9, 11, 11, 11, 14},
		FreezeRow: headerRow,
	}
	if len(data.Summary) > 0 {
		s1.AutoFilter = fmt.Sprintf("A%d:Y%d", headerRow, headerRow+len(data.Summary))
	}
	_ = lastRow

	// ---- Sheet 2: 逐语句明细 ----
	var drows [][]xlsx.Cell
	dheaders := []string{
		"XML 文件", "场景", "语句ID", "序号", "类型", "左影响行数", "右影响行数",
		"左均毫秒", "左最小毫秒", "左中值毫秒", "左最大毫秒",
		"右均毫秒", "右最小毫秒", "右中值毫秒", "右最大毫秒", "耗时比", "结果相同", "差异归因", "标记偏慢", "备注",
	}
	drows = append(drows, headerCells(dheaders))
	for _, d := range data.Details {
		sameStyle := xlsx.StyleGreen
		if d.ResultSame != "是" {
			sameStyle = xlsx.StyleRed
		}
		kindStyle := xlsx.StyleCell
		if d.DiffKind != DiffKindNone {
			kindStyle = xlsx.StyleRed
		}
		drows = append(drows, []xlsx.Cell{
			{Value: d.XML, Style: xlsx.StyleCellWrap},
			{Value: d.Scene, Style: xlsx.StyleCellWrap},
			{Value: d.StmtID, Style: xlsx.StyleCellWrap},
			{Value: d.Seq, Style: xlsx.StyleCellRight},
			{Value: string(d.Kind), Style: xlsx.StyleCell},
			{Value: d.LeftAffected, Style: xlsx.StyleCellRight},
			{Value: d.RightAffected, Style: xlsx.StyleCellRight},
			{Value: roundMs3(parseF(d.LeftAvg)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.LeftMin)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.LeftMedian)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.LeftMax)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.RightAvg)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.RightMin)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.RightMedian)), Style: xlsx.StyleNum3Right},
			{Value: roundMs3(parseF(d.RightMax)), Style: xlsx.StyleNum3Right},
			{Value: round2(parseF(d.Ratio)), Style: xlsx.StyleNum2Right},
			{Value: d.ResultSame, Style: sameStyle},
			{Value: d.DiffCause, Style: kindStyle},
			{Value: d.Flagged, Style: xlsx.StyleCell},
			{Value: d.Note, Style: xlsx.StyleCellWrap},
		})
	}
	s2 := xlsx.Sheet{
		Name:      "逐语句明细",
		Rows:      drows,
		ColWidths: []float64{17, 14, 18, 7, 9, 13, 13, 11, 11, 11, 11, 11, 11, 11, 11, 9, 10, 13, 10, 14},
		FreezeRow: 1,
	}
	if len(data.Details) > 0 {
		s2.AutoFilter = fmt.Sprintf("A1:T%d", len(data.Details)+1)
	}

	sheets := []xlsx.Sheet{s1, s2}

	// ---- Sheet 3: 环境与方法 (only when metadata provided) ----
	if len(opts.MethodLines) > 0 {
		var mrows [][]xlsx.Cell
		mrows = append(mrows, []xlsx.Cell{
			{Value: "项目", Style: xlsx.StyleHeader},
			{Value: "内容", Style: xlsx.StyleHeader},
		})
		for _, kv := range opts.MethodLines {
			mrows = append(mrows, []xlsx.Cell{
				{Value: kv[0], Style: xlsx.StyleCellWrap},
				{Value: kv[1], Style: xlsx.StyleCellWrap},
			})
		}
		sheets = append(sheets, xlsx.Sheet{
			Name: "环境与方法", Rows: mrows, ColWidths: []float64{16, 95}, FreezeRow: 1,
		})
	}

	return xlsx.Write(opts.XLSXPath, sheets)
}

func headerCells(headers []string) []xlsx.Cell {
	out := make([]xlsx.Cell, len(headers))
	for i, h := range headers {
		out[i] = xlsx.Cell{Value: h, Style: xlsx.StyleHeader}
	}
	return out
}

func cellT(v int) xlsx.Cell { return xlsx.Cell{Value: v, Style: xlsx.StyleTotalRight} }

func parseF(s string) interface{} {
	if s == "" {
		return ""
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return s
}

// roundMs3 rounds a millisecond timing to three decimals for the Excel
// numeric cell, whose numFmt "#,##0.000" adds the thousands separator while
// keeping the value numeric. It accepts both float64 (summary fields) and
// string (detail fields) so the renderer can treat both views uniformly;
// non-numeric values pass through. This mirrors formatMs3's rounding used by
// the text surfaces (perf.csv / terminal / Markdown) so all surfaces agree.
func roundMs3(v interface{}) interface{} {
	r3 := func(ms float64) float64 { return math.Round(ms*1000) / 1000 }
	switch x := v.(type) {
	case float64:
		return r3(x)
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return r3(f)
		}
	}
	return v
}

// round2 rounds a dimensionless ratio to two decimals for display. The ratio
// is a multiplier (right/left), not a percentage; its magnitude is unchanged,
// only precision is reduced from the data layer's four decimals. It accepts
// float64 (summary) and string (detail) so both Excel views are uniform;
// non-numeric values pass through. The data layer keeps the raw ratio.
func round2(v interface{}) interface{} {
	r2 := func(x float64) float64 { return math.Round(x*100) / 100 }
	switch x := v.(type) {
	case float64:
		return r2(x)
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return r2(f)
		}
	}
	return v
}

func renderMarkdown(data *ReportData, opts RenderReportOptions) error {
	var b strings.Builder
	b.WriteString("# " + data.Title + "\n\n")
	if opts.EnvNote != "" {
		b.WriteString("> " + opts.EnvNote + "\n\n")
	}
	b.WriteString("## 一、总览\n\n")
	b.WriteString("| XML | 场景 | 动态标签 | select数 | gen形态 | 左run | 右run | cmp相同 | cmp差异 | 退出码 | 左均ms | 右均ms | 耗时比 | 影响行数差异 |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range data.Summary {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %d | %d | %d | %d | %d | %s | %s | %.2f | %d |\n",
			s.XML, s.Scene, s.Tags, s.Selects, s.Shapes, s.LeftCases, s.RightCases,
			s.CmpSame, s.CmpDiff, s.ExitCode, formatMs3(s.LeftAvgMS), formatMs3(s.RightAvgMS), s.RatioAvg, s.DiffRowsAffected)
	}
	tot := map[string]int{}
	for _, s := range data.Summary {
		tot["selects"] += s.Selects
		tot["shapes"] += s.Shapes
		tot["left"] += s.LeftCases
		tot["right"] += s.RightCases
		tot["same"] += s.CmpSame
		tot["diff"] += s.CmpDiff
		tot["total"] += s.CmpTotal
		tot["affected"] += s.DiffRowsAffected
	}
	fmt.Fprintf(&b, "| **合计** | %d 个 XML | | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** | 0 | | | | **%d** |\n\n",
		len(data.Summary), tot["selects"], tot["shapes"], tot["left"], tot["right"], tot["same"], tot["diff"], tot["affected"])
	b.WriteString("## 二、结论\n\n")
	fmt.Fprintf(&b, "- 共 %d 个 XML、%d 条 select，exhaustive 展开 %d 个 SQL 形态。\n", len(data.Summary), tot["selects"], tot["shapes"])
	fmt.Fprintf(&b, "- cmp 逐行严格比对：%d 相同、%d 差异。\n", tot["same"], tot["diff"])
	b.WriteString("- 逐语句耗时（左右 avg/min/median/max、耗时比、是否偏慢）见 Excel 报表「逐语句明细」页。\n\n")
	if err := os.MkdirAll(filepath.Dir(opts.MarkdownPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(opts.MarkdownPath, []byte(b.String()), 0644)
}
