package sqlfuzz

import (
	"fmt"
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
	}
	rows = append(rows, headerCells(overviewHeaders))
	headerRow := len(rows) // 1-based row number of the header
	for _, s := range data.Summary {
		diffStyle := xlsx.StyleGreen
		if s.CmpDiff > 0 {
			diffStyle = xlsx.StyleRed
		}
		rows = append(rows, []xlsx.Cell{
			{Value: s.XML, Style: xlsx.StyleCellWrap},
			{Value: s.Scene, Style: xlsx.StyleCellWrap},
			{Value: s.Tags, Style: xlsx.StyleCellWrap},
			{Value: s.Selects, Style: xlsx.StyleCell},
			{Value: s.Shapes, Style: xlsx.StyleCell},
			{Value: s.LeftCases, Style: xlsx.StyleCell},
			{Value: s.RightCases, Style: xlsx.StyleCell},
			{Value: s.CmpSame, Style: xlsx.StyleCell},
			{Value: s.CmpDiff, Style: diffStyle},
			{Value: s.CmpTotal, Style: xlsx.StyleCell},
			{Value: s.ExitCode, Style: xlsx.StyleCell},
			{Value: s.LeftAvgMS, Style: xlsx.StyleCell},
			{Value: s.RightAvgMS, Style: xlsx.StyleCell},
			{Value: s.RatioAvg, Style: xlsx.StyleCell},
			{Value: s.FlaggedSlower, Style: xlsx.StyleCell},
			{Value: s.ResultSameRows, Style: xlsx.StyleCell},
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
	rows = append(rows, tr)

	lastRow := len(rows)
	s1 := xlsx.Sheet{
		Name:      "总览",
		Rows:      rows,
		ColWidths: []float64{17, 14, 34, 10, 11, 11, 11, 10, 10, 10, 9, 11, 11, 11, 11, 12},
		FreezeRow: headerRow,
	}
	if len(data.Summary) > 0 {
		s1.AutoFilter = fmt.Sprintf("A%d:P%d", headerRow, headerRow+len(data.Summary))
	}
	_ = lastRow

	// ---- Sheet 2: 逐语句明细 ----
	var drows [][]xlsx.Cell
	dheaders := []string{
		"XML 文件", "场景", "语句ID", "序号", "左均", "左最小", "左中值", "左最大",
		"右均", "右最小", "右中值", "右最大", "耗时比", "结果相同", "标记偏慢", "备注",
	}
	drows = append(drows, headerCells(dheaders))
	for _, d := range data.Details {
		sameStyle := xlsx.StyleGreen
		if d.ResultSame != "是" {
			sameStyle = xlsx.StyleRed
		}
		drows = append(drows, []xlsx.Cell{
			{Value: d.XML, Style: xlsx.StyleCellWrap},
			{Value: d.Scene, Style: xlsx.StyleCellWrap},
			{Value: d.StmtID, Style: xlsx.StyleCellWrap},
			{Value: d.Seq, Style: xlsx.StyleCell},
			{Value: parseF(d.LeftAvg), Style: xlsx.StyleCell},
			{Value: parseF(d.LeftMin), Style: xlsx.StyleCell},
			{Value: parseF(d.LeftMedian), Style: xlsx.StyleCell},
			{Value: parseF(d.LeftMax), Style: xlsx.StyleCell},
			{Value: parseF(d.RightAvg), Style: xlsx.StyleCell},
			{Value: parseF(d.RightMin), Style: xlsx.StyleCell},
			{Value: parseF(d.RightMedian), Style: xlsx.StyleCell},
			{Value: parseF(d.RightMax), Style: xlsx.StyleCell},
			{Value: parseF(d.Ratio), Style: xlsx.StyleCell},
			{Value: d.ResultSame, Style: sameStyle},
			{Value: d.Flagged, Style: xlsx.StyleCell},
			{Value: d.Note, Style: xlsx.StyleCellWrap},
		})
	}
	s2 := xlsx.Sheet{
		Name:      "逐语句明细",
		Rows:      drows,
		ColWidths: []float64{17, 14, 18, 7, 9, 9, 9, 9, 9, 9, 9, 9, 9, 10, 10, 14},
		FreezeRow: 1,
	}
	if len(data.Details) > 0 {
		s2.AutoFilter = fmt.Sprintf("A1:P%d", len(data.Details)+1)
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

func cellT(v int) xlsx.Cell { return xlsx.Cell{Value: v, Style: xlsx.StyleTotal} }

func parseF(s string) interface{} {
	if s == "" {
		return ""
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return s
}

func renderMarkdown(data *ReportData, opts RenderReportOptions) error {
	var b strings.Builder
	b.WriteString("# " + data.Title + "\n\n")
	if opts.EnvNote != "" {
		b.WriteString("> " + opts.EnvNote + "\n\n")
	}
	b.WriteString("## 一、总览\n\n")
	b.WriteString("| XML | 场景 | 动态标签 | select数 | gen形态 | 左run | 右run | cmp相同 | cmp差异 | 退出码 | 左均ms | 右均ms | 耗时比 |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range data.Summary {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d | %d | %d | %d | %d | %d | %.4f | %.4f | %.4f |\n",
			s.XML, s.Scene, s.Tags, s.Selects, s.Shapes, s.LeftCases, s.RightCases,
			s.CmpSame, s.CmpDiff, s.ExitCode, s.LeftAvgMS, s.RightAvgMS, s.RatioAvg)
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
	}
	fmt.Fprintf(&b, "| **合计** | %d 个 XML | | **%d** | **%d** | **%d** | **%d** | **%d** | **%d** | 0 | | | |\n\n",
		len(data.Summary), tot["selects"], tot["shapes"], tot["left"], tot["right"], tot["same"], tot["diff"])
	b.WriteString("## 二、结论\n\n")
	fmt.Fprintf(&b, "- 共 %d 个 XML、%d 条 select，exhaustive 展开 %d 个 SQL 形态。\n", len(data.Summary), tot["selects"], tot["shapes"])
	fmt.Fprintf(&b, "- cmp 逐行严格比对：%d 相同、%d 差异。\n", tot["same"], tot["diff"])
	b.WriteString("- 逐语句耗时（左右 avg/min/median/max、耗时比、是否偏慢）见 Excel 报表「逐语句明细」页。\n\n")
	if err := os.MkdirAll(filepath.Dir(opts.MarkdownPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(opts.MarkdownPath, []byte(b.String()), 0644)
}
