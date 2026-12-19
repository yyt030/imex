package sqlfuzz

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCaseDir builds a minimal per-XML artifact directory that mirrors the
// outputs of gen/run/cmp, so CollectReport can be tested without a database.
func writeCaseDir(t *testing.T, root, name string) {
	t.Helper()
	d := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(d, "sql"), 0755); err != nil {
		t.Fatal(err)
	}
	left := `{"id":"q1","seq":1,"sql_sha256":"a","sql":"SELECT 1","status":"ok","elapsed_ms":{"avg":1.0,"min":0.5,"median":0.9,"max":2.0,"p95":1.9}}
{"id":"q2","seq":1,"sql_sha256":"b","sql":"SELECT 2","status":"ok","elapsed_ms":{"avg":3.0,"min":2.0,"median":2.9,"max":4.0,"p95":3.9}}
`
	right := `{"id":"q1","seq":1,"sql_sha256":"a","sql":"SELECT 1","status":"ok","elapsed_ms":{"avg":2.0,"min":1.0,"median":1.9,"max":3.0,"p95":2.9}}
{"id":"q2","seq":1,"sql_sha256":"b","sql":"SELECT 2","status":"ok","elapsed_ms":{"avg":6.0,"min":4.0,"median":5.9,"max":8.0,"p95":7.9}}
`
	cmp := "sqlfuzz compare：共 2 条语句\n================\n[q1.1] 相同\n[q2.1] 相同\n\n================\n汇总：2 相同，0 差异，共 2 条\n"
	perf := "语句ID,序号,左侧平均毫秒,左侧最小毫秒,左侧中值毫秒,左侧最大毫秒,右侧平均毫秒,右侧最小毫秒,右侧中值毫秒,右侧最大毫秒,耗时比,结果相同,标记偏慢,备注\n" +
		"q1,1,1.000,0.500,0.900,2.000,2.000,1.000,1.900,3.000,2.0000,是,否,\n" +
		"q2,1,3.000,2.000,2.900,4.000,6.000,4.000,5.900,8.000,2.0000,是,是,\n"
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(d, "left.jsonl"), left)
	write(filepath.Join(d, "right.jsonl"), right)
	write(filepath.Join(d, "cmp.txt"), cmp)
	write(filepath.Join(d, "perf.csv"), perf)
	write(filepath.Join(d, "sql", "q1.001.sql"), "SELECT 1\n")
	write(filepath.Join(d, "sql", "q2.001.sql"), "SELECT 2\n")
}

func TestCollectReport(t *testing.T) {
	root := t.TempDir()
	writeCaseDir(t, root, "01_static")
	writeCaseDir(t, root, "03_if_multi")

	meta := map[string]SceneMeta{
		"01_static":   {Scene: "静态查询", Tags: "无动态标签"},
		"03_if_multi": {Scene: "多条件 if", Tags: "3×<if>"},
	}
	data, err := CollectReport(root, CollectReportOptions{Title: "单测报表", SceneMeta: meta})
	if err != nil {
		t.Fatal(err)
	}
	if data.Title != "单测报表" {
		t.Errorf("title = %q", data.Title)
	}
	if len(data.Summary) != 2 || len(data.Details) != 4 {
		t.Fatalf("summary=%d details=%d, want 2/4", len(data.Summary), len(data.Details))
	}
	s := data.Summary[0]
	if s.XML != "01_static" || s.Scene != "静态查询" || s.Tags != "无动态标签" {
		t.Errorf("case0 meta = %+v", s)
	}
	if s.Selects != 2 || s.Shapes != 2 || s.LeftCases != 2 || s.RightCases != 2 {
		t.Errorf("case0 counts = %+v", s)
	}
	// verdict is recomputed from left/right.jsonl via CompareReports, NOT read
	// from cmp.txt/perf.csv; both q1/q2 are identical so same=2, diff=0, exit=0.
	if s.CmpSame != 2 || s.CmpDiff != 0 || s.CmpTotal != 2 || s.ExitCode != 0 {
		t.Errorf("case0 cmp = %+v", s)
	}
	if s.LeftAvgMS != 2 || s.RightAvgMS != 4 {
		t.Errorf("case0 avg latency = %.2f/%.2f, want 2/4", s.LeftAvgMS, s.RightAvgMS)
	}
	// latencyRatio=0 so nothing is flagged slower; both results are same.
	if s.RatioAvg != 2 || s.FlaggedSlower != 0 || s.ResultSameRows != 2 {
		t.Errorf("case0 perf = %+v", s)
	}
	// second case inferred scene from directory name
	if data.Summary[1].Scene != "多条件 if" {
		t.Errorf("case1 scene = %q (from metadata)", data.Summary[1].Scene)
	}
	if data.Details[0].StmtID != "q1" || data.Details[0].ResultSame != "是" || data.Details[0].Ratio != "2.0000" {
		t.Errorf("detail0 = %+v", data.Details[0])
	}
}

// TestCollectReportLatencyRatio proves --latency-ratio flows through to the
// perf flag decision, exactly as in `sqlfuzz compare`.
func TestCollectReportLatencyRatio(t *testing.T) {
	root := t.TempDir()
	writeCaseDir(t, root, "01_static")
	data, err := CollectReport(root, CollectReportOptions{LatencyRatio: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	// both statements have right/left ratio = 2 >= 1.5 -> both flagged
	if data.Summary[0].FlaggedSlower != 2 {
		t.Errorf("flagged = %d, want 2", data.Summary[0].FlaggedSlower)
	}
	for _, d := range data.Details {
		if d.Flagged != "是" {
			t.Errorf("%s flagged = %q, want 是", d.StmtID, d.Flagged)
		}
	}
}

// TestCollectReportWithoutCompareArtifacts proves report stands on its own:
// delete cmp.txt and perf.csv, and the verdict/performance still derive from
// the two run reports. This is the core of the cmp/rpt data-layer merge.
func TestCollectReportWithoutCompareArtifacts(t *testing.T) {
	root := t.TempDir()
	writeCaseDir(t, root, "01_static")
	d := filepath.Join(root, "01_static")
	os.Remove(filepath.Join(d, "cmp.txt"))
	os.Remove(filepath.Join(d, "perf.csv"))
	data, err := CollectReport(root, CollectReportOptions{})
	if err != nil {
		t.Fatalf("report must work without cmp.txt/perf.csv: %v", err)
	}
	s := data.Summary[0]
	if s.CmpSame != 2 || s.CmpDiff != 0 || s.CmpTotal != 2 || len(data.Details) != 2 {
		t.Errorf("derived without cmp artifacts: %+v details=%d", s, len(data.Details))
	}
}

// TestCollectReportExitCodeOnDiff proves a difference sets the CI-gate exit
// code, replacing the old always-zero dead field.
func TestCollectReportExitCodeOnDiff(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "01_static")
	if err := os.MkdirAll(filepath.Join(d, "sql"), 0755); err != nil {
		t.Fatal(err)
	}
	left := `{"id":"q1","seq":1,"sql_sha256":"a","status":"ok","columns":["c"],"rows":[[1]],"elapsed_ms":{"avg":1.0,"min":0.5,"median":0.9,"max":2.0,"p95":1.9}}
`
	right := `{"id":"q1","seq":1,"sql_sha256":"a","status":"ok","columns":["c"],"rows":[[2]],"elapsed_ms":{"avg":2.0,"min":1.0,"median":1.9,"max":3.0,"p95":2.9}}
`
	if err := os.WriteFile(filepath.Join(d, "left.jsonl"), []byte(left), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "right.jsonl"), []byte(right), 0644); err != nil {
		t.Fatal(err)
	}
	data, err := CollectReport(root, CollectReportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := data.Summary[0]
	if s.CmpDiff != 1 || s.ExitCode != 3 {
		t.Errorf("diff case: diff=%d exit=%d, want 1/3", s.CmpDiff, s.ExitCode)
	}
	if data.Details[0].ResultSame != "否" {
		t.Errorf("diff detail ResultSame = %q, want 否", data.Details[0].ResultSame)
	}
}

func TestCollectReportInferScene(t *testing.T) {
	root := t.TempDir()
	writeCaseDir(t, root, "07_trim")
	data, err := CollectReport(root, CollectReportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if data.Summary[0].Scene != "trim" {
		t.Errorf("inferred scene = %q, want trim", data.Summary[0].Scene)
	}
	if data.Title == "" {
		t.Error("default title empty")
	}
}

func TestCollectReportErrors(t *testing.T) {
	if _, err := CollectReport(filepath.Join(t.TempDir(), "missing"), CollectReportOptions{}); err == nil {
		t.Error("expected error for missing dir")
	}
	empty := t.TempDir()
	if _, err := CollectReport(empty, CollectReportOptions{}); err == nil {
		t.Error("expected error for empty dir")
	}
}

func TestLoadSceneMeta(t *testing.T) {
	m, err := LoadSceneMeta("")
	if err != nil || len(m) != 0 {
		t.Fatalf("empty path: %v %v", m, err)
	}
	p := filepath.Join(t.TempDir(), "meta.json")
	if err := os.WriteFile(p, []byte(`{"a":{"scene":"A场景","tags":"tag"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	m, err = LoadSceneMeta(p)
	if err != nil {
		t.Fatal(err)
	}
	if m["a"].Scene != "A场景" || m["a"].Tags != "tag" {
		t.Errorf("meta = %+v", m)
	}
}

func TestRenderUnifiedReport(t *testing.T) {
	root := t.TempDir()
	writeCaseDir(t, root, "01_static")
	data, err := CollectReport(root, CollectReportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	xlsxPath := filepath.Join(t.TempDir(), "r.xlsx")
	mdPath := filepath.Join(t.TempDir(), "r.md")
	err = RenderUnifiedReport(data, RenderReportOptions{
		XLSXPath: xlsxPath, MarkdownPath: mdPath,
		EnvNote:     "A vs B",
		MethodLines: [][2]string{{"项目", "内容"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(xlsxPath); err != nil || fi.Size() < 100 {
		t.Errorf("xlsx not written: %v", err)
	}
	md, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "## 一、总览") || !strings.Contains(string(md), "A vs B") {
		t.Errorf("markdown missing sections: %s", md)
	}
}

// TestFormatMs3 confirms the shared text timing formatter: milliseconds with
// three decimals and a thousands separator at >=1000ms. It backs perf.csv,
// terminal reports and Markdown so those surfaces agree byte-for-byte.
func TestFormatMs3(t *testing.T) {
	cases := []struct {
		ms   float64
		want string
	}{
		{1234.567, "1,234.567"},        // thousands separator
		{12345.6789, "12,345.679"},     // two groups + rounding
		{999.9996, "1,000.000"},        // rounding carries into a new group
		{1000, "1,000.000"},            // exactly 1000
		{0.1273, "0.127"},              // sub-ms, three decimals
		{0.5, "0.500"},                 // fixed three decimals
		{2, "2.000"},                   // no separator below 1000
		{-1234.5, "-1,234.500"},        // negative grouping
		{1234567.891, "1,234,567.891"}, // multiple groups
	}
	for _, c := range cases {
		if got := formatMs3(c.ms); got != c.want {
			t.Errorf("formatMs3(%v) = %q, want %q", c.ms, got, c.want)
		}
	}
}

// TestRoundMs3 confirms the Excel numeric helper rounds to three decimals
// (the numFmt adds the grouping) and passes non-numeric values through.
func TestRoundMs3(t *testing.T) {
	cases := []struct {
		in   interface{}
		want float64
	}{
		{float64(1234.5678), 1234.568},
		{float64(0.1273), 0.127},
		{"6.0000", 6.0},
		{"2.0000", 2.0},
	}
	for _, c := range cases {
		got, ok := roundMs3(c.in).(float64)
		if !ok {
			t.Fatalf("roundMs3(%v) did not return float64: %T", c.in, roundMs3(c.in))
		}
		if math.Abs(got-c.want) > 1e-9 {
			t.Errorf("roundMs3(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := roundMs3("n/a"); got != "n/a" {
		t.Errorf("non-numeric passthrough = %v", got)
	}
}

// TestRound2 confirms the Excel ratio helper rounds to two decimals without
// changing the multiplier's magnitude (ratio is right/left, not a percentage),
// and passes non-numeric values through.
func TestRound2(t *testing.T) {
	cases := []struct {
		in   interface{}
		want float64
	}{
		{float64(1.4631), 1.46},
		{float64(3.0), 3.0},
		{float64(0.005), 0.01}, // rounds up at the half
		{float64(12.345), 12.35},
		{"2.0000", 2.0}, // detail string field
		{"1.555", 1.56},
	}
	for _, c := range cases {
		got, ok := round2(c.in).(float64)
		if !ok {
			t.Fatalf("round2(%v) did not return float64: %T", c.in, round2(c.in))
		}
		if math.Abs(got-c.want) > 1e-9 {
			t.Errorf("round2(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := round2("n/a"); got != "n/a" {
		t.Errorf("non-numeric passthrough = %v", got)
	}
}
