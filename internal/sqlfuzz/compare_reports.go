package sqlfuzz

import (
	"encoding/csv"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// formatMs3 renders a millisecond timing for display: rounded to three
// decimals, with a thousands separator when |ms| >= 1000 (e.g. 1234.567 ->
// "1,234.567", 0.1273 -> "0.127"). It is the single source of truth for the
// text-based timing surfaces (perf.csv, terminal, Markdown); the data layer
// stays in raw milliseconds. Excel uses a numeric cell with numFmt "#,##0.000"
// so the value stays numeric while displaying the same grouping.
func formatMs3(ms float64) string {
	rounded := math.Round(ms*1000) / 1000
	neg := ""
	if rounded < 0 {
		neg = "-"
		rounded = -rounded
	}
	s := strconv.FormatFloat(rounded, 'f', 3, 64)
	dot := strings.IndexByte(s, '.')
	intPart, frac := s, ""
	if dot >= 0 {
		intPart, frac = s[:dot], s[dot:]
	}
	var b strings.Builder
	b.WriteString(neg)
	for i := 0; i < len(intPart); i++ {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(intPart[i])
	}
	b.WriteString(frac)
	return b.String()
}

// DiffKind is a stable, machine-readable classification of why two aligned
// statements differ. Same statements carry DiffKindNone. It is derived from
// the comparison core and never changes the same/diff verdict itself — it
// only labels the verdict so reports can triage differences by cause.
type DiffKind string

const (
	DiffKindNone         DiffKind = ""                // same
	DiffKindMissing      DiffKind = "missing"         // statement present on only one side
	DiffKindOneSidedErr  DiffKind = "one-sided-error" // one side errored, the other did not
	DiffKindStatus       DiffKind = "status"          // both errored but status/message differ
	DiffKindRowCount     DiffKind = "row-count"       // different number of rows
	DiffKindColumnCount  DiffKind = "column-count"    // different number of columns (or row width)
	DiffKindHeader       DiffKind = "header"          // column names differ
	DiffKindRowOrder     DiffKind = "row-order"       // same row set, different order
	DiffKindCellValue    DiffKind = "cell-value"      // at least one cell value differs
	DiffKindDigest       DiffKind = "digest"          // digest-only reports: result digests differ
	DiffKindRowsAffected DiffKind = "rows-affected"   // DML statements: affected-row count differs
)

// Label returns the Chinese display name for a difference kind. Empty for
// DiffKindNone (same).
func (k DiffKind) Label() string {
	switch k {
	case DiffKindMissing:
		return "单侧缺失"
	case DiffKindOneSidedErr:
		return "一侧报错"
	case DiffKindStatus:
		return "状态/报错不一致"
	case DiffKindRowCount:
		return "行数不同"
	case DiffKindColumnCount:
		return "列数不同"
	case DiffKindHeader:
		return "列名不同"
	case DiffKindRowOrder:
		return "行序不同"
	case DiffKindCellValue:
		return "单元格值不同"
	case DiffKindDigest:
		return "结果摘要不同"
	case DiffKindRowsAffected:
		return "影响行数不同"
	default:
		return ""
	}
}

// DiffKindCounts aggregates difference kinds over a set of aligned verdicts.
type DiffKindCounts map[DiffKind]int

// Total returns the sum of all classified differences.
func (c DiffKindCounts) Total() int {
	var n int
	for _, v := range c {
		n += v
	}
	return n
}

// CompareOptions carries the optional knobs of the comparison core. The
// zero value is fully backward-compatible: ratio flagging off, no absolute
// floor. LatencyRatio flags statements whose right/left ratio >= N;
// MinAbsMS additionally requires the right side's absolute average latency to
// be >= this many milliseconds, so sub-millisecond jitter is not flagged.
type CompareOptions struct {
	LatencyRatio float64
	MinAbsMS     float64
}

// Error messages embed the database name, which necessarily differs between
// the two sides of a cross-database comparison. Left as-is, two identical
// errors ("Table 'db1.users' doesn't exist" vs "'db2.users' ...") would be
// reported as DIFF. These patterns rewrite the schema qualifier of a quoted
// identifier to a wildcard so the two sides compare equal; the error code and
// the rest of the message are preserved, so genuinely different errors still
// differ. Both the MySQL form ('db.table') and the separated-quote forms
// (`db`.`table`, "db"."table") are handled.
var (
	dbQualifiedSameQuote = regexp.MustCompile("(['\"`])([A-Za-z0-9_$]+)[.]([A-Za-z0-9_$]+)")
	dbQualifiedSplit     = regexp.MustCompile("(['\"`])([A-Za-z0-9_$]+)(['\"`])[.](['\"`])([A-Za-z0-9_$]+)")
)

// normaliseError collapses pieces of an error message that vary purely
// because the two sides use different database names.
func normaliseError(err string) string {
	if err == "" {
		return err
	}
	// Separated-quote form first: `db`.`table` -> `*.`table`
	s := dbQualifiedSplit.ReplaceAllString(err, "$1*.$3$4$5")
	// Then same-quote form: 'db.table' -> '*.table'
	return dbQualifiedSameQuote.ReplaceAllString(s, "$1*.$3$1")
}

// CompareResult is the full result of a `sqlfuzz compare` run: the aligned verdicts
// plus same/diff counts.
type CompareResult struct {
	Entries   []EntryVerdict
	Same      int
	Diff      int
	DiffKinds DiffKindCounts // classification of each differing statement, by cause
}

// EntryVerdict is one aligned pair of report cases.
type EntryVerdict struct {
	ID                string
	Seq               int
	Same              bool
	DiffKind          DiffKind      // why the pair differs (DiffKindNone when same)
	MissingSide       string        // "", "left" or "right"
	Kind              StatementKind // select / insert / update / delete
	StatusLeft        string
	StatusRight       string
	LeftRowsAffected  *int64 // DML only; nil for SELECT
	RightRowsAffected *int64
	RowDiff           *RowDiff
	LeftMS            float64 // average, kept for the latency ratio / flag decision
	RightMS           float64 // average, kept for the latency ratio / flag decision
	LeftStats         ElapsedStats
	RightStats        ElapsedStats
	LatencyRatio      float64
	PerfNote          string // non-empty when the right side is slower than the ratio
}

// CompareReports aligns two run reports and compares them row by row in order.
// It is the backward-compatible wrapper: the latency-ratio threshold is passed
// through with no absolute floor (MinAbsMS=0), so behaviour is byte-identical
// to the pre-absolute-threshold implementation.
func CompareReports(left, right []ReportCase, latencyRatio float64) CompareResult {
	return CompareReportsWithOptions(left, right, CompareOptions{LatencyRatio: latencyRatio})
}

// CompareReportsWithOptions aligns two run reports and compares them row by row
// in order. Matching is on (ID, Seq) first, then SQLSHA256 for cases left
// unmatched, so a report produced from differently-named files still lines up.
// Anything still unmatched is a diff (missing on one side).
func CompareReportsWithOptions(left, right []ReportCase, opts CompareOptions) CompareResult {
	result := CompareResult{DiffKinds: DiffKindCounts{}}

	rightByKey := map[string]ReportCase{}
	rightBySHA := map[string][]int{}
	for i, c := range right {
		rightByKey[idSeqKey(c.ID, c.Seq)] = c
		if c.SQLSHA256 != "" {
			rightBySHA[c.SQLSHA256] = append(rightBySHA[c.SQLSHA256], i)
		}
	}

	matchedRight := map[int]bool{}
	type pair struct{ l, r *ReportCase }
	var pairs []pair
	var unmatchedL []*ReportCase

	// Pass 1: match on (ID, Seq).
	for i := range left {
		lc := &left[i]
		key := idSeqKey(lc.ID, lc.Seq)
		if rc, ok := rightByKey[key]; ok {
			// Find the original right index for this key.
			for j := range right {
				if !matchedRight[j] && idSeqKey(right[j].ID, right[j].Seq) == key {
					rr := right[j]
					pairs = append(pairs, pair{lc, &rr})
					matchedRight[j] = true
					break
				}
			}
			_ = rc
		} else {
			unmatchedL = append(unmatchedL, lc)
		}
	}

	// Pass 2: match remaining left on SQLSHA256.
	for _, lc := range unmatchedL {
		found := -1
		if lc.SQLSHA256 != "" {
			for _, j := range rightBySHA[lc.SQLSHA256] {
				if !matchedRight[j] {
					found = j
					break
				}
			}
		}
		if found >= 0 {
			rr := right[found]
			pairs = append(pairs, pair{lc, &rr})
			matchedRight[found] = true
		} else {
			pairs = append(pairs, pair{lc, nil})
		}
	}

	// Any right still unmatched is missing on the left.
	for j := range right {
		if !matchedRight[j] {
			rr := right[j]
			pairs = append(pairs, pair{nil, &rr})
		}
	}

	for _, p := range pairs {
		v := comparePair(p.l, p.r, opts)
		if v.Same {
			result.Same++
		} else {
			result.Diff++
			result.DiffKinds[v.DiffKind]++
		}
		result.Entries = append(result.Entries, v)
	}
	return result
}

func comparePair(l, r *ReportCase, opts CompareOptions) EntryVerdict {
	if l == nil && r == nil {
		return EntryVerdict{Same: true}
	}
	if l == nil {
		return EntryVerdict{ID: r.ID, Seq: r.Seq, MissingSide: "left", DiffKind: DiffKindMissing, Kind: r.Kind, StatusRight: r.Status, RightRowsAffected: r.RowsAffected, RightMS: r.ElapsedMS.Avg, RightStats: r.ElapsedMS}
	}
	if r == nil {
		return EntryVerdict{ID: l.ID, Seq: l.Seq, MissingSide: "right", DiffKind: DiffKindMissing, Kind: l.Kind, StatusLeft: l.Status, LeftRowsAffected: l.RowsAffected, LeftMS: l.ElapsedMS.Avg, LeftStats: l.ElapsedMS}
	}
	v := EntryVerdict{
		ID: l.ID, Seq: l.Seq,
		Kind:       l.Kind,
		StatusLeft: l.Status, StatusRight: r.Status,
		LeftRowsAffected: l.RowsAffected, RightRowsAffected: r.RowsAffected,
		LeftMS: l.ElapsedMS.Avg, RightMS: r.ElapsedMS.Avg,
		LeftStats: l.ElapsedMS, RightStats: r.ElapsedMS,
	}

	// Status: both errored with the same text is treated as the same outcome,
	// matching the legacy CompareOrdered semantics. Error text is normalised
	// first so a schema-qualified identifier (e.g. 'db1.t' vs 'db2.t') does not
	// turn the same error into a false DIFF across two differently-named DBs.
	if l.Status != r.Status || normaliseError(l.Error) != normaliseError(r.Error) {
		v.RowDiff = &RowDiff{Column: "status", Left: l.Status + " " + l.Error, Right: r.Status + " " + r.Error}
		if l.Status == "error" || r.Status == "error" {
			v.DiffKind = DiffKindOneSidedErr
		} else {
			v.DiffKind = DiffKindStatus
		}
		return v
	}
	if l.Status == "error" {
		v.Same = true
	} else if l.RowsAffected != nil || r.RowsAffected != nil || l.Kind.IsDML() || r.Kind.IsDML() {
		// DML outcome: compare the affected-row counts. A driver that cannot
		// report a count (nil) on one side while the other reports one is a
		// difference; both nil degrades to "same" (nothing to compare).
		if l.RowsAffected == nil || r.RowsAffected == nil {
			if l.RowsAffected != r.RowsAffected {
				v.RowDiff = &RowDiff{Column: "rows-affected", Left: fmtAffected(l.RowsAffected), Right: fmtAffected(r.RowsAffected)}
				v.DiffKind = DiffKindRowsAffected
				return v
			}
			v.Same = true
		} else if *l.RowsAffected != *r.RowsAffected {
			v.RowDiff = &RowDiff{Column: "rows-affected", Left: fmtAffected(l.RowsAffected), Right: fmtAffected(r.RowsAffected)}
			v.DiffKind = DiffKindRowsAffected
			return v
		} else {
			v.Same = true
		}
	} else if len(l.Rows) == 0 && len(r.Rows) == 0 && (l.RowsDigest != "" || r.RowsDigest != "") {
		// Digest-only reports: compare the result digests.
		if l.RowsDigest != r.RowsDigest {
			v.RowDiff = &RowDiff{Column: "digest", Left: l.RowsDigest, Right: r.RowsDigest}
			v.DiffKind = DiffKindDigest
			return v
		}
		v.Same = true
	} else {
		same, diff := compareCells(l.Columns, l.Rows, r.Columns, r.Rows)
		if !same {
			v.RowDiff = diff
			v.DiffKind = classifyRowDiff(diff, l, r)
			return v
		}
		v.Same = true
	}

	if opts.LatencyRatio > 0 && l.ElapsedMS.Avg > 0 {
		ratio := r.ElapsedMS.Avg / l.ElapsedMS.Avg
		v.LatencyRatio = ratio
		// Both gates must pass: relative ratio AND (when set) absolute floor.
		if ratio >= opts.LatencyRatio && r.ElapsedMS.Avg >= opts.MinAbsMS {
			v.PerfNote = "右侧较慢"
		}
	}
	return v
}

// classifyRowDiff maps the first mismatching cell to a stable cause. A cell
// value mismatch is upgraded to "row-order" only when the two sides carry the
// same multiset of rows (canonicalised, ignoring order) — i.e. the engine
// returned the same rows in a different sequence.
func classifyRowDiff(diff *RowDiff, l, r *ReportCase) DiffKind {
	if diff == nil {
		return DiffKindCellValue
	}
	switch diff.Column {
	case "column-count", "col-count":
		return DiffKindColumnCount
	case "header":
		return DiffKindHeader
	case "row-count":
		return DiffKindRowCount
	}
	if l != nil && r != nil && sameRowMultiset(l, r) {
		return DiffKindRowOrder
	}
	return DiffKindCellValue
}

// sameRowMultiset reports whether the two cases contain the same rows as an
// unordered multiset, using the same case-insensitive value normalisation as
// the ordered comparison. It is only called on a cell-value mismatch to tell
// a pure row-order change apart from a genuine value difference.
func sameRowMultiset(l, r *ReportCase) bool {
	if len(l.Rows) != len(r.Rows) {
		return false
	}
	canon := func(cols []string, rows [][]any) []string {
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			var b strings.Builder
			for ci := range row {
				b.WriteByte(0)
				b.WriteString(cellString(row[ci]))
			}
			out = append(out, b.String())
		}
		sort.Strings(out)
		return out
	}
	ls, rs := canon(l.Columns, l.Rows), canon(r.Columns, r.Rows)
	for i := range ls {
		if ls[i] != rs[i] {
			return false
		}
	}
	return true
}

// compareCells applies the ordered, case-insensitive, value-normalised cell
// comparison to JSON round-tripped cells (string or nil).
func compareCells(lCols []string, lRows [][]any, rCols []string, rRows [][]any) (bool, *RowDiff) {
	if len(lCols) != len(rCols) {
		return false, &RowDiff{Column: "column-count", Left: strconv.Itoa(len(lCols)), Right: strconv.Itoa(len(rCols))}
	}
	for i := range lCols {
		if !strings.EqualFold(lCols[i], rCols[i]) {
			return false, &RowDiff{Col: i + 1, Column: "header", Left: lCols[i], Right: rCols[i]}
		}
	}
	if len(lRows) != len(rRows) {
		return false, &RowDiff{Column: "row-count", Left: strconv.Itoa(len(lRows)), Right: strconv.Itoa(len(rRows))}
	}
	for ri := range lRows {
		if len(lRows[ri]) != len(rRows[ri]) {
			return false, &RowDiff{Row: ri + 1, Column: "col-count", Left: strconv.Itoa(len(lRows[ri])), Right: strconv.Itoa(len(rRows[ri]))}
		}
		for ci := range lRows[ri] {
			lv, rv := cellString(lRows[ri][ci]), cellString(rRows[ri][ci])
			if lv != rv {
				col := ""
				if ci < len(rCols) {
					col = rCols[ci]
				}
				return false, &RowDiff{Row: ri + 1, Col: ci + 1, Column: col, Left: lv, Right: rv}
			}
		}
	}
	return true, nil
}

func idSeqKey(id string, seq int) string { return id + "#" + strconv.Itoa(seq) }

// fmtAffected renders an affected-row count for display; nil means the driver
// did not report a count.
func fmtAffected(n *int64) string {
	if n == nil {
		return "无"
	}
	return strconv.FormatInt(*n, 10)
}

// PerfReport is the optional structured performance comparison emitted by
// `sqlfuzz compare --perf-report`. It is deliberately separate from the
// correctness analysis: a slower right-hand side is reported, never failed.
// All timing values are wall-clock milliseconds taken from the run reports.
type PerfReport struct {
	LatencyThreshold float64 // the --latency-ratio value in effect (0 = off)
	MinAbsMS         float64 // the --min-abs-ms absolute floor in effect (0 = off)
	FlaggedSlower    int     // statements at or above both thresholds
	Total            int     // aligned statements
	Statements       []PerfStatement
}

// PerfStatement is one aligned pair's performance view. Ratio is right/left;
// it is zero when the left side has no timing, in which case flagged is false.
// ResultSame carries the correctness verdict for context only — performance is
// never part of the same/diff decision.
type PerfStatement struct {
	ID                string
	Seq               int
	Kind              StatementKind // select / insert / update / delete
	LeftRowsAffected  *int64
	RightRowsAffected *int64
	LeftMS            float64 // average (ratio basis)
	LeftMinMS         float64
	LeftMedianMS      float64
	LeftMaxMS         float64
	RightMS           float64 // average (ratio basis)
	RightMinMS        float64
	RightMedianMS     float64
	RightMaxMS        float64
	Ratio             float64
	ResultSame        bool
	DiffKind          DiffKind // difference cause (DiffKindNone when same); not written to perf.csv
	FlaggedSlower     bool
	Note              string // missing side, etc.
}

// BuildPerfReport derives a self-contained performance report from an aligned
// CompareResult. It is the backward-compatible wrapper with no absolute floor
// (MinAbsMS=0), so perf.csv bytes are unchanged for existing callers.
func BuildPerfReport(res CompareResult, threshold float64) PerfReport {
	return BuildPerfReportWithOptions(res, CompareOptions{LatencyRatio: threshold})
}

// BuildPerfReportWithOptions derives a self-contained performance report from
// an aligned CompareResult. The ratio is always computed from the recorded
// average latencies so the report is useful even without --latency-ratio; the
// thresholds only control the flagged_slower marker (0 = off).
func BuildPerfReportWithOptions(res CompareResult, opts CompareOptions) PerfReport {
	rep := PerfReport{LatencyThreshold: opts.LatencyRatio, MinAbsMS: opts.MinAbsMS, Total: len(res.Entries)}
	for _, e := range res.Entries {
		st := PerfStatement{
			ID:                e.ID,
			Seq:               e.Seq,
			Kind:              e.Kind,
			LeftRowsAffected:  e.LeftRowsAffected,
			RightRowsAffected: e.RightRowsAffected,
			LeftMS:            e.LeftMS,
			LeftMinMS:         e.LeftStats.Min,
			LeftMedianMS:      e.LeftStats.Median,
			LeftMaxMS:         e.LeftStats.Max,
			RightMS:           e.RightMS,
			RightMinMS:        e.RightStats.Min,
			RightMedianMS:     e.RightStats.Median,
			RightMaxMS:        e.RightStats.Max,
			ResultSame:        e.Same,
			DiffKind:          e.DiffKind,
		}
		if e.LeftMS > 0 {
			st.Ratio = e.RightMS / e.LeftMS
		}
		if opts.LatencyRatio > 0 && st.Ratio >= opts.LatencyRatio && st.RightMS >= opts.MinAbsMS {
			st.FlaggedSlower = true
			rep.FlaggedSlower++
		}
		if e.MissingSide != "" {
			st.Note = localizeSide(e.MissingSide) + "侧缺失"
		} else if st.Ratio == 0 {
			st.Note = "左侧无耗时数据"
		}
		rep.Statements = append(rep.Statements, st)
	}
	return rep
}

// RenderPerfReport writes the performance report as a CSV table. It is a pure
// serialisation of BuildPerfReport and never affects the exit verdict. The
// first row is a header so the file opens directly in Excel / other
// spreadsheets; note fields containing commas are quoted by encoding/csv.
//
// Timings are shown in milliseconds with three decimals and thousands
// separators (formatMs3); the ratio is a dimensionless multiplier shown with
// two decimals. The underlying PerfStatement / ElapsedMS values remain raw
// milliseconds.
func RenderPerfReport(out io.Writer, rep PerfReport) error {
	w := csv.NewWriter(out)
	if err := w.Write([]string{
		"语句ID", "序号",
		"左侧平均毫秒", "左侧最小毫秒", "左侧中值毫秒", "左侧最大毫秒",
		"右侧平均毫秒", "右侧最小毫秒", "右侧中值毫秒", "右侧最大毫秒",
		"耗时比", "结果相同", "标记偏慢", "备注",
	}); err != nil {
		return err
	}
	f2 := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	for _, st := range rep.Statements {
		row := []string{
			st.ID,
			strconv.Itoa(st.Seq),
			formatMs3(st.LeftMS), formatMs3(st.LeftMinMS), formatMs3(st.LeftMedianMS), formatMs3(st.LeftMaxMS),
			formatMs3(st.RightMS), formatMs3(st.RightMinMS), formatMs3(st.RightMedianMS), formatMs3(st.RightMaxMS),
			f2(st.Ratio),
			cnBool(st.ResultSame),
			cnBool(st.FlaggedSlower),
			st.Note,
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
