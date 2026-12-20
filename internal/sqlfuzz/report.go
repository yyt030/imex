package sqlfuzz

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// This file implements the data collection layer for `imex sqlfuzz report`:
// given a root directory whose immediate subdirectories each hold the artifacts
// of one mapper XML (left.jsonl, right.jsonl, sql/*.sql), it re-runs the SAME
// comparison core as `sqlfuzz compare` (CompareReports + BuildPerfReport) and
// collects a per-XML summary plus per-statement detail rows. The renderer
// (Excel/Markdown) lives in the cmd layer; this package only produces plain
// structs so the collecting logic is unit-testable without a spreadsheet.
//
// It deliberately does NOT parse cmp.txt or perf.csv. Those are human-facing
// serialisations of a comparison; treating them as an input interface was a
// brittle text coupling (a wording/header change silently broke the report)
// and meant `report` could not run without first running `compare`. Deriving
// everything from the run reports keeps one source of truth for the same/diff
// verdict and lets `report` stand on its own.

// ReportSummary is the aggregate view of one mapper XML case.
type ReportSummary struct {
	XML            string  // directory name (the XML case name)
	Scene          string  // human scene label (from metadata or inferred)
	Tags           string  // dynamic-tag description (from metadata)
	Selects        int     // distinct statement ids seen on the left report
	Shapes         int     // number of generated .sql files
	LeftCases      int     // statement count in left.jsonl
	RightCases     int     // statement count in right.jsonl
	CmpSame        int     // identical statements from the fresh comparison
	CmpDiff        int     // differing statements from the fresh comparison
	CmpTotal       int     // total aligned statements from the fresh comparison
	ExitCode       int     // 3 when any difference (CI gate would fail), else 0
	LeftAvgMS      float64 // mean of per-statement average latency, left
	RightAvgMS     float64 // mean of per-statement average latency, right
	RatioAvg       float64 // mean of per-statement right/left ratio
	FlaggedSlower  int     // statements flagged slower in perf.csv
	ResultSameRows int     // statements marked same in perf.csv
	// Difference-cause breakdown (P2): counts of each DiffKind for this XML.
	DiffRowCount     int
	DiffColumnCount  int
	DiffHeader       int
	DiffRowOrder     int
	DiffCellValue    int
	DiffMissing      int
	DiffError        int
	DiffDigest       int
	DiffRowsAffected int
}

// ReportDetail is one aligned statement's performance view, derived from
// BuildPerfReport (the same struct RenderPerfReport serialises to perf.csv).
type ReportDetail struct {
	XML           string
	Scene         string
	StmtID        string
	Seq           string
	Kind          StatementKind
	LeftAffected  string // affected-row count for DML, empty for SELECT
	RightAffected string
	LeftAvg       string
	LeftMin       string
	LeftMedian    string
	LeftMax       string
	RightAvg      string
	RightMin      string
	RightMedian   string
	RightMax      string
	Ratio         string
	ResultSame    string
	DiffKind      DiffKind // difference cause; DiffKindNone when same
	DiffCause     string   // Chinese display label of DiffKind (empty when same)
	Flagged       string
	Note          string
}

// ReportData is the complete collected dataset.
type ReportData struct {
	Title     string
	Summary   []ReportSummary
	Details   []ReportDetail
	DiffKinds DiffKindCounts // global difference-cause breakdown across all cases
}

// SceneMeta describes one XML case. SceneMetaFile is a JSON object keyed by
// the case (directory) name; absent entries fall back to inferred labels.
type SceneMeta struct {
	Scene string `json:"scene"`
	Tags  string `json:"tags"`
}

// CollectReportOptions controls CollectReport.
type CollectReportOptions struct {
	Title        string               // report title; empty uses a default
	SceneMeta    map[string]SceneMeta // optional per-case scene/tags metadata
	Names        []string             // optional explicit case-name list & order; nil = all subdirs sorted
	LatencyRatio float64              // perf flag threshold, mirrors cmp --latency-ratio (0 = off)
	MinAbsMS     float64              // absolute perf floor, mirrors cmp --min-abs-ms (0 = off)
}

// CollectReport scans root for case subdirectories and collects all data.
func CollectReport(root string, opts CollectReportOptions) (*ReportData, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat input dir %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("input dir %s is not a directory", root)
	}

	names := opts.Names
	if names == nil {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, fmt.Errorf("read input dir %s: %w", root, err)
		}
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
	}

	data := &ReportData{Title: opts.Title, DiffKinds: DiffKindCounts{}}
	if data.Title == "" {
		data.Title = "sqlfuzz gen/run/cmp 统一报表"
	}
	for _, name := range names {
		caseDir := filepath.Join(root, name)
		sum, details, kinds, err := collectOne(caseDir, name, opts)
		if err != nil {
			return nil, err
		}
		data.Summary = append(data.Summary, sum)
		data.Details = append(data.Details, details...)
		for k, v := range kinds {
			data.DiffKinds[k] += v
		}
	}
	if len(data.Summary) == 0 {
		return nil, fmt.Errorf("no case subdirectories found under %s", root)
	}
	return data, nil
}

func collectOne(caseDir, name string, opts CollectReportOptions) (ReportSummary, []ReportDetail, DiffKindCounts, error) {
	sum := ReportSummary{XML: name}
	if m, ok := opts.SceneMeta[name]; ok {
		sum.Scene = m.Scene
		sum.Tags = m.Tags
	}
	if sum.Scene == "" {
		sum.Scene = inferScene(name)
	}

	// left / right reports -> case count, distinct selects, mean latency.
	left, err := ReadReport(filepath.Join(caseDir, "left.jsonl"))
	if err != nil {
		return sum, nil, nil, fmt.Errorf("%s: read left.jsonl: %w", name, err)
	}
	right, err := ReadReport(filepath.Join(caseDir, "right.jsonl"))
	if err != nil {
		return sum, nil, nil, fmt.Errorf("%s: read right.jsonl: %w", name, err)
	}
	sum.LeftCases = len(left)
	sum.RightCases = len(right)
	seen := map[string]bool{}
	var lavg, ravg []float64
	for _, c := range left {
		seen[c.ID] = true
		lavg = append(lavg, c.ElapsedMS.Avg)
	}
	for _, c := range right {
		ravg = append(ravg, c.ElapsedMS.Avg)
	}
	sum.Selects = len(seen)
	sum.LeftAvgMS = round4(mean(lavg))
	sum.RightAvgMS = round4(mean(ravg))

	// generated SQL shapes.
	if sqlFiles, err := SQLFileNames(filepath.Join(caseDir, "sql")); err == nil {
		sum.Shapes = len(sqlFiles)
	}

	// THE single source of truth: reuse the exact comparison core `sqlfuzz
	// compare` uses. No cmp.txt regex, no perf.csv header parsing.
	copts := CompareOptions{LatencyRatio: opts.LatencyRatio, MinAbsMS: opts.MinAbsMS}
	result := CompareReportsWithOptions(left, right, copts)
	sum.CmpSame = result.Same
	sum.CmpDiff = result.Diff
	sum.CmpTotal = len(result.Entries)
	if result.Diff > 0 {
		sum.ExitCode = 3 // mirrors `compare --fail-on-diff`'s CI gate
	}
	// P2: fold the classified causes into the per-XML summary row.
	kinds := result.DiffKinds
	sum.DiffRowCount = kinds[DiffKindRowCount]
	sum.DiffColumnCount = kinds[DiffKindColumnCount]
	sum.DiffHeader = kinds[DiffKindHeader]
	sum.DiffRowOrder = kinds[DiffKindRowOrder]
	sum.DiffCellValue = kinds[DiffKindCellValue]
	sum.DiffMissing = kinds[DiffKindMissing]
	sum.DiffError = kinds[DiffKindOneSidedErr] + kinds[DiffKindStatus]
	sum.DiffDigest = kinds[DiffKindDigest]
	sum.DiffRowsAffected = kinds[DiffKindRowsAffected]

	// Per-statement detail comes from the same BuildPerfReport that backs
	// perf.csv, so the rendered strings are byte-identical to a cmp run.
	perf := BuildPerfReportWithOptions(result, copts)
	var ratios []float64
	details := make([]ReportDetail, 0, len(perf.Statements))
	for _, st := range perf.Statements {
		ratios = append(ratios, st.Ratio)
		if st.ResultSame {
			sum.ResultSameRows++
		}
		if st.FlaggedSlower {
			sum.FlaggedSlower++
		}
		details = append(details, perfStatementDetail(st, name, sum.Scene))
	}
	sum.RatioAvg = round4(mean(ratios))
	return sum, details, kinds, nil
}

// perfStatementDetail formats a PerfStatement into the string-valued detail
// row the report renderer expects. Formatting matches RenderPerfReport's f4
// and cnBool so the values are identical to a perf.csv produced by cmp.
func perfStatementDetail(st PerfStatement, xmlName, scene string) ReportDetail {
	f4 := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	detail := ReportDetail{
		XML:         xmlName + ".xml",
		Scene:       scene,
		StmtID:      st.ID,
		Seq:         strconv.Itoa(st.Seq),
		Kind:        st.Kind,
		LeftAvg:     f4(st.LeftMS),
		LeftMin:     f4(st.LeftMinMS),
		LeftMedian:  f4(st.LeftMedianMS),
		LeftMax:     f4(st.LeftMaxMS),
		RightAvg:    f4(st.RightMS),
		RightMin:    f4(st.RightMinMS),
		RightMedian: f4(st.RightMedianMS),
		RightMax:    f4(st.RightMaxMS),
		Ratio:       f4(st.Ratio),
		ResultSame:  cnBool(st.ResultSame),
		DiffKind:    st.DiffKind,
		DiffCause:   st.DiffKind.Label(),
		Flagged:     cnBool(st.FlaggedSlower),
		Note:        st.Note,
	}
	if st.Kind.IsDML() {
		detail.LeftAffected = fmtAffected(st.LeftRowsAffected)
		detail.RightAffected = fmtAffected(st.RightRowsAffected)
	}
	return detail
}

// LoadSceneMeta reads an optional JSON metadata file mapping case name to
// {scene, tags}. An empty path returns an empty map.
func LoadSceneMeta(path string) (map[string]SceneMeta, error) {
	out := map[string]SceneMeta{}
	if strings.TrimSpace(path) == "" {
		return out, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read scene meta %s: %w", path, err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("parse scene meta %s: %w", path, err)
	}
	return out, nil
}

// inferScene derives a readable scene label from a case directory name such as
// "03_if_multi" -> "if multi".
func inferScene(name string) string {
	s := name
	if i := strings.Index(s, "_"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(s, "_", " ")
	return strings.TrimSpace(s)
}

func mean(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func round4(v float64) float64 {
	return float64(int64(v*10000+0.5)) / 10000
}

// WriteJSONDump writes the collected data as JSON (useful for reproducibility
// and for the Python reference script's report_data.json).
func WriteJSONDump(path string, data *ReportData) error {
	b, err := json.MarshalIndent(struct {
		Title     string          `json:"title"`
		Summary   []ReportSummary `json:"summary"`
		Details   []ReportDetail  `json:"details"`
		DiffKinds DiffKindCounts  `json:"diff_kinds"`
	}{data.Title, data.Summary, data.Details, data.DiffKinds}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0644)
}
