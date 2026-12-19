package sqlfuzz

import (
	"encoding/csv"
	"io"
	"regexp"
	"strconv"
	"strings"
)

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
	Entries []EntryVerdict
	Same    int
	Diff    int
}

// EntryVerdict is one aligned pair of report cases.
type EntryVerdict struct {
	ID           string
	Seq          int
	Same         bool
	MissingSide  string // "", "left" or "right"
	StatusLeft   string
	StatusRight  string
	RowDiff      *RowDiff
	LeftMS       float64 // average, kept for the latency ratio / flag decision
	RightMS      float64 // average, kept for the latency ratio / flag decision
	LeftStats    ElapsedStats
	RightStats   ElapsedStats
	LatencyRatio float64
	PerfNote     string // non-empty when the right side is slower than the ratio
}

// CompareReports aligns two run reports and compares them row by row in order.
// Matching is on (ID, Seq) first, then SQLSHA256 for cases left unmatched, so a
// report produced from differently-named files still lines up. Anything still
// unmatched is a diff (missing on one side).
func CompareReports(left, right []ReportCase, latencyRatio float64) CompareResult {
	result := CompareResult{}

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
		v := comparePair(p.l, p.r, latencyRatio)
		if v.Same {
			result.Same++
		} else {
			result.Diff++
		}
		result.Entries = append(result.Entries, v)
	}
	return result
}

func comparePair(l, r *ReportCase, latencyRatio float64) EntryVerdict {
	if l == nil && r == nil {
		return EntryVerdict{Same: true}
	}
	if l == nil {
		return EntryVerdict{ID: r.ID, Seq: r.Seq, MissingSide: "left", StatusRight: r.Status, RightMS: r.ElapsedMS.Avg, RightStats: r.ElapsedMS}
	}
	if r == nil {
		return EntryVerdict{ID: l.ID, Seq: l.Seq, MissingSide: "right", StatusLeft: l.Status, LeftMS: l.ElapsedMS.Avg, LeftStats: l.ElapsedMS}
	}
	v := EntryVerdict{
		ID: l.ID, Seq: l.Seq,
		StatusLeft: l.Status, StatusRight: r.Status,
		LeftMS: l.ElapsedMS.Avg, RightMS: r.ElapsedMS.Avg,
		LeftStats: l.ElapsedMS, RightStats: r.ElapsedMS,
	}

	// Status: both errored with the same text is treated as the same outcome,
	// matching the legacy CompareOrdered semantics. Error text is normalised
	// first so a schema-qualified identifier (e.g. 'db1.t' vs 'db2.t') does not
	// turn the same error into a false DIFF across two differently-named DBs.
	if l.Status != r.Status || normaliseError(l.Error) != normaliseError(r.Error) {
		v.RowDiff = &RowDiff{Column: "status", Left: l.Status + " " + l.Error, Right: r.Status + " " + r.Error}
		return v
	}
	if l.Status == "error" {
		v.Same = true
	} else if len(l.Rows) == 0 && len(r.Rows) == 0 && (l.RowsDigest != "" || r.RowsDigest != "") {
		// Digest-only reports: compare the result digests.
		if l.RowsDigest != r.RowsDigest {
			v.RowDiff = &RowDiff{Column: "digest", Left: l.RowsDigest, Right: r.RowsDigest}
			return v
		}
		v.Same = true
	} else {
		same, diff := compareCells(l.Columns, l.Rows, r.Columns, r.Rows)
		if !same {
			v.RowDiff = diff
			return v
		}
		v.Same = true
	}

	if latencyRatio > 0 && l.ElapsedMS.Avg > 0 {
		ratio := r.ElapsedMS.Avg / l.ElapsedMS.Avg
		v.LatencyRatio = ratio
		if ratio >= latencyRatio {
			v.PerfNote = "右侧较慢"
		}
	}
	return v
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

// PerfReport is the optional structured performance comparison emitted by
// `sqlfuzz compare --perf-report`. It is deliberately separate from the
// correctness analysis: a slower right-hand side is reported, never failed.
// All timing values are wall-clock milliseconds taken from the run reports.
type PerfReport struct {
	LatencyThreshold float64 // the --latency-ratio value in effect (0 = off)
	FlaggedSlower    int     // statements at or above the threshold
	Total            int     // aligned statements
	Statements       []PerfStatement
}

// PerfStatement is one aligned pair's performance view. Ratio is right/left;
// it is zero when the left side has no timing, in which case flagged is false.
// ResultSame carries the correctness verdict for context only — performance is
// never part of the same/diff decision.
type PerfStatement struct {
	ID            string
	Seq           int
	LeftMS        float64 // average (ratio basis)
	LeftMinMS     float64
	LeftMedianMS  float64
	LeftMaxMS     float64
	RightMS       float64 // average (ratio basis)
	RightMinMS    float64
	RightMedianMS float64
	RightMaxMS    float64
	Ratio         float64
	ResultSame    bool
	FlaggedSlower bool
	Note          string // missing side, etc.
}

// BuildPerfReport derives a self-contained performance report from an aligned
// CompareResult. The ratio is always computed from the recorded average
// latencies so the report is useful even without --latency-ratio; the threshold
// only controls the flagged_slower marker (0 disables flagging).
func BuildPerfReport(res CompareResult, threshold float64) PerfReport {
	rep := PerfReport{LatencyThreshold: threshold, Total: len(res.Entries)}
	for _, e := range res.Entries {
		st := PerfStatement{
			ID:            e.ID,
			Seq:           e.Seq,
			LeftMS:        e.LeftMS,
			LeftMinMS:     e.LeftStats.Min,
			LeftMedianMS:  e.LeftStats.Median,
			LeftMaxMS:     e.LeftStats.Max,
			RightMS:       e.RightMS,
			RightMinMS:    e.RightStats.Min,
			RightMedianMS: e.RightStats.Median,
			RightMaxMS:    e.RightStats.Max,
			ResultSame:    e.Same,
		}
		if e.LeftMS > 0 {
			st.Ratio = e.RightMS / e.LeftMS
		}
		if threshold > 0 && st.Ratio >= threshold {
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
	f4 := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	for _, st := range rep.Statements {
		row := []string{
			st.ID,
			strconv.Itoa(st.Seq),
			f4(st.LeftMS), f4(st.LeftMinMS), f4(st.LeftMedianMS), f4(st.LeftMaxMS),
			f4(st.RightMS), f4(st.RightMinMS), f4(st.RightMedianMS), f4(st.RightMaxMS),
			f4(st.Ratio),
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
