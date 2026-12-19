package sqlfuzz

import (
	"bytes"
	"encoding/csv"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func sampleForTest() *Sampler {
	return &Sampler{
		Columns:     map[string][]string{"id": {"1", "2", "3"}, "name": {"bob", "alice"}},
		ColumnNames: []string{"id", "name"},
		TypeFamily:  map[string]string{"id": "integer", "name": "string"},
	}
}

func mapperForTest(t *testing.T) []*Statement {
	t.Helper()
	m, err := ParseMapper([]byte(`<mapper namespace="x">
		<select id="findUser">SELECT id, name FROM users WHERE id = #{id}</select>
	</mapper>`))
	if err != nil {
		t.Fatal(err)
	}
	return m.Selects
}

func TestGenerateFilesDeterministic(t *testing.T) {
	stmts := mapperForTest(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	entriesA, err := GenerateFiles(dirA, rand.New(rand.NewSource(42)), sampleForTest(), stmts, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	entriesB, err := GenerateFiles(dirB, rand.New(rand.NewSource(42)), sampleForTest(), stmts, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entriesA) != 10 || len(entriesB) != 10 {
		t.Fatalf("want 10 files, got %d / %d", len(entriesA), len(entriesB))
	}
	for i := range entriesA {
		if entriesA[i].SQLSHA256 != entriesB[i].SQLSHA256 {
			t.Fatalf("entry %d differs across same seed", i)
		}
		a, _ := os.ReadFile(filepath.Join(dirA, entriesA[i].File))
		b, _ := os.ReadFile(filepath.Join(dirB, entriesB[i].File))
		if string(a) != string(b) {
			t.Fatalf("file %s differs across same seed", entriesA[i].File)
		}
	}
	// File names are <id>.<seq>.sql
	if entriesA[0].File != "findUser.001.sql" {
		t.Fatalf("unexpected file name %q", entriesA[0].File)
	}
}

func TestGenerateFilesDedup(t *testing.T) {
	// No dynamic tags and a single sample value per column: all shapes are
	// identical, so dedup must collapse them to one.
	stmts := mapperForTest(t)
	single := &Sampler{
		Columns:     map[string][]string{"id": {"1"}, "name": {"bob"}},
		ColumnNames: []string{"id", "name"},
		TypeFamily:  map[string]string{"id": "integer", "name": "string"},
	}
	dir := t.TempDir()
	entries, err := GenerateFiles(dir, rand.New(rand.NewSource(1)), single, stmts, 5, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("dedup should leave 1 file, got %d", len(entries))
	}
	if entries[0].Seq != 1 || entries[0].File != "findUser.001.sql" {
		t.Fatalf("dedup file not renumbered: %+v", entries[0])
	}
}

func TestManifestAndReportRoundTrip(t *testing.T) {
	dir := t.TempDir()
	entries := []ManifestEntry{{ID: "a", Seq: 1, File: "a.001.sql", Seed: 7, SQLSHA256: "abc"}}
	if err := WriteManifest(dir, entries); err != nil {
		t.Fatal(err)
	}
	got, err := ReadManifest(dir)
	if err != nil || len(got) != 1 || got[0].ID != "a" || got[0].Seed != 7 {
		t.Fatalf("manifest round trip: %+v %v", got, err)
	}

	cases := []ReportCase{{
		ID: "a", Seq: 1, SQLSHA256: "abc", SQL: "SELECT 1", Status: "ok",
		ElapsedMS: ElapsedStats{Avg: 1.5, Min: 1, Max: 2, P95: 2},
		Columns:   []string{"id"},
		Rows:      [][]any{{"1"}, {nil}},
	}}
	rpt := filepath.Join(dir, "report.jsonl")
	if err := WriteReport(rpt, cases); err != nil {
		t.Fatal(err)
	}
	gotCases, err := ReadReport(rpt)
	if err != nil || len(gotCases) != 1 {
		t.Fatalf("report round trip: %+v %v", gotCases, err)
	}
	// NULL must survive JSON as nil, distinct from a string.
	if gotCases[0].Rows[1][0] != nil {
		t.Fatalf("NULL did not survive JSON: %#v", gotCases[0].Rows[1][0])
	}
	if gotCases[0].ElapsedMS.Avg != 1.5 {
		t.Fatalf("timing did not survive: %+v", gotCases[0].ElapsedMS)
	}
}

func TestStatsFromDurations(t *testing.T) {
	s := statsFromDurations([]float64{5, 1, 3, 2})
	if s.Min != 1 || s.Max != 5 || s.Avg != 2.75 {
		t.Fatalf("unexpected stats: %+v", s)
	}
	// Even count: median is the mean of the two middle values (2 and 3).
	if s.Median != 2.5 {
		t.Errorf("even-count median = %v, want 2.5", s.Median)
	}
	if s.P95 < 1 || s.P95 > 5 {
		t.Fatalf("p95 out of range: %v", s.P95)
	}
	// Odd count: median is the middle value itself.
	if odd := statsFromDurations([]float64{9, 1, 4}); odd.Median != 4 {
		t.Errorf("odd-count median = %v, want 4", odd.Median)
	}
}

func TestCompareReportsOrderedAndMissing(t *testing.T) {
	rows := [][]any{{"1", "bob"}, {"2", "alice"}}
	left := []ReportCase{{
		ID: "findUser", Seq: 1, SQLSHA256: "x", Status: "ok",
		Columns: []string{"id", "name"}, Rows: rows,
		ElapsedMS: ElapsedStats{Avg: 10},
	}}
	rightSame := []ReportCase{{
		ID: "findUser", Seq: 1, SQLSHA256: "x", Status: "ok",
		Columns: []string{"ID", "NAME"}, Rows: rows,
		ElapsedMS: ElapsedStats{Avg: 20},
	}}
	res := CompareReports(left, rightSame, 1.5)
	if res.Same != 1 || res.Diff != 0 {
		t.Fatalf("expected same, got same=%d diff=%d", res.Same, res.Diff)
	}
	if res.Entries[0].PerfNote == "" {
		t.Fatal("expected latency note at 2x with ratio 1.5")
	}

	// Change one cell -> diff at row 2 col 2.
	rightDiff := []ReportCase{{
		ID: "findUser", Seq: 1, SQLSHA256: "x", Status: "ok",
		Columns: []string{"id", "name"},
		Rows:    [][]any{{"1", "bob"}, {"2", "CHANGED"}},
	}}
	res = CompareReports(left, rightDiff, 0)
	if res.Diff != 1 || res.Entries[0].RowDiff == nil {
		t.Fatalf("expected diff, got %+v", res.Entries[0])
	}
	rd := res.Entries[0].RowDiff
	if rd.Row != 2 || rd.Col != 2 || rd.Column != "name" || rd.Left != "alice" || rd.Right != "CHANGED" {
		t.Fatalf("unexpected first diff: %+v", rd)
	}

	// Missing on right -> diff.
	res = CompareReports(left, nil, 0)
	if res.Diff != 1 || res.Entries[0].MissingSide != "right" {
		t.Fatalf("expected missing-on-right diff, got %+v", res.Entries[0])
	}
}

func TestCompareReportsSameErrorBothSides(t *testing.T) {
	left := []ReportCase{{ID: "a", Seq: 1, Status: "error", Error: "syntax error"}}
	right := []ReportCase{{ID: "a", Seq: 1, Status: "error", Error: "syntax error"}}
	res := CompareReports(left, right, 0)
	if res.Same != 1 || res.Diff != 0 {
		t.Fatalf("same error should be same: %+v", res)
	}
	right[0].Error = "different error"
	res = CompareReports(left, right, 0)
	if res.Diff != 1 {
		t.Fatalf("different error should be diff: %+v", res)
	}
}

func TestCompareReportsDigestMode(t *testing.T) {
	left := []ReportCase{{ID: "a", Seq: 1, Status: "ok", RowsDigest: "d1"}}
	right := []ReportCase{{ID: "a", Seq: 1, Status: "ok", RowsDigest: "d1"}}
	res := CompareReports(left, right, 0)
	if res.Same != 1 {
		t.Fatal("matching digests should be same")
	}
	right[0].RowsDigest = "d2"
	res = CompareReports(left, right, 0)
	if res.Diff != 1 {
		t.Fatal("different digests should be diff")
	}
}

func TestIDSeqFromFileName(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
		seq  int
	}{
		{"findUser.001.sql", "findUser", 1},
		{"a.123.sql", "a", 123},
		{"nosuffix.sql", "nosuffix", 0},
	} {
		id, seq := IDSeqFromFileName(tc.name)
		if id != tc.id || seq != tc.seq {
			t.Errorf("%s -> (%q,%d), want (%q,%d)", tc.name, id, seq, tc.id, tc.seq)
		}
	}
}

// --- Regression: dynamic <include refid="${...}"> (defect A) ---

func TestGenerateDynamicRefidExpandsToRealFragment(t *testing.T) {
	// A mapper whose <sql> fragment is included via a variable refid. MyBatis
	// resolves the id at runtime; sqlfuzz must expand one of the real <sql> ids
	// instead of failing the whole mapper with "not found".
	xml := []byte(`<mapper namespace="x">
		<sql id="cols">id, name, age</sql>
		<select id="q">SELECT <include refid="${sqlToInclude}"/> FROM users</select>
	</mapper>`)
	m, err := ParseMapper(xml)
	if err != nil {
		t.Fatal(err)
	}
	gen := NewGenerator(rand.New(rand.NewSource(42)), testSampler())
	for i := 0; i < 40; i++ {
		sql, err := gen.Generate(m.Selects[0])
		if err != nil {
			t.Fatalf("generate %d: %v", i, err)
		}
		if !strings.Contains(sql, "id, name, age") {
			t.Fatalf("dynamic refid did not expand a real fragment: %q", sql)
		}
		if strings.Contains(sql, "${") || strings.Contains(sql, "#{") {
			t.Fatalf("unresolved placeholder: %q", sql)
		}
	}
}

func TestGenerateDynamicRefidDeterministic(t *testing.T) {
	xml := []byte(`<mapper namespace="x">
		<sql id="a">id</sql><sql id="b">name</sql><sql id="c">age</sql>
		<select id="q">SELECT <include refid="${which}"/> FROM users</select>
	</mapper>`)
	m, _ := ParseMapper(xml)
	genA := NewGenerator(rand.New(rand.NewSource(9)), testSampler())
	genB := NewGenerator(rand.New(rand.NewSource(9)), testSampler())
	for i := 0; i < 20; i++ {
		a, errA := genA.Generate(m.Selects[0])
		b, errB := genB.Generate(m.Selects[0])
		if errA != nil || errB != nil || a != b {
			t.Fatalf("seed not deterministic at %d: A=%q (%v) B=%q (%v)", i, a, errA, b, errB)
		}
	}
}

func TestDynamicRefidNoFragmentFailsCleanly(t *testing.T) {
	// No <sql> fragment at all: dynamic refid cannot expand, must return a
	// clear error rather than panic or emitting "${...}" into SQL.
	xml := []byte(`<mapper namespace="x">
		<select id="q">SELECT <include refid="${which}"/> FROM users</select>
	</mapper>`)
	m, _ := ParseMapper(xml)
	gen := NewGenerator(rand.New(rand.NewSource(1)), testSampler())
	if _, err := gen.Generate(m.Selects[0]); err == nil {
		t.Fatal("expected error when no fragment can satisfy dynamic refid")
	}
}

// --- Regression: cross-database error normalisation (defect B) ---

func TestCompareReportsCrossDBSameError(t *testing.T) {
	cases := []struct {
		name  string
		left  string
		right string
		want  string // "same" or "diff"
	}{
		{
			name:  "mysql single-quoted db.table",
			left:  "Error 1146 (42S02): Table 'fuzzleft.users' doesn't exist",
			right: "Error 1146 (42S02): Table 'fuzzright.users' doesn't exist",
			want:  "same",
		},
		{
			name:  "backtick separated db.table",
			left:  "Error 1146: Table `fuzzleft`.`users` doesn't exist",
			right: "Error 1146: Table `fuzzright`.`users` doesn't exist",
			want:  "same",
		},
		{
			name:  "pg double-quoted db.table",
			left:  `ERROR: relation "fuzzleft.users" does not exist`,
			right: `ERROR: relation "fuzzright.users" does not exist`,
			want:  "same",
		},
		{
			name:  "different table still diff",
			left:  "Error 1146: Table 'fuzzleft.users' doesn't exist",
			right: "Error 1146: Table 'fuzzright.orders' doesn't exist",
			want:  "diff",
		},
		{
			name:  "different error code still diff",
			left:  "Error 1146: Table 'fuzzleft.users' doesn't exist",
			right: "Error 1064: syntax error near 'fuzzright.users'",
			want:  "diff",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			left := []ReportCase{{ID: "a", Seq: 1, Status: "error", Error: tc.left}}
			right := []ReportCase{{ID: "a", Seq: 1, Status: "error", Error: tc.right}}
			res := CompareReports(left, right, 0)
			if tc.want == "same" && (res.Same != 1 || res.Diff != 0) {
				t.Fatalf("expected same, got same=%d diff=%d (%+v)", res.Same, res.Diff, res.Entries[0])
			}
			if tc.want == "diff" && res.Diff != 1 {
				t.Fatalf("expected diff, got same=%d diff=%d (%+v)", res.Same, res.Diff, res.Entries[0])
			}
		})
	}
}

// TestBuildPerfReport verifies the structured performance report derives
// per-statement timing and the flagged-slower marker without touching the
// correctness verdict, and that it is off by default (threshold 0).
func TestBuildPerfReport(t *testing.T) {
	left := []ReportCase{
		{ID: "fast", Seq: 1, Status: "ok", ElapsedMS: ElapsedStats{Avg: 10, Min: 8, Median: 9, Max: 12}},
		{ID: "slow", Seq: 2, Status: "ok", ElapsedMS: ElapsedStats{Avg: 5, Min: 4, Median: 5, Max: 6}},
	}
	right := []ReportCase{
		{ID: "fast", Seq: 1, Status: "ok", ElapsedMS: ElapsedStats{Avg: 12, Min: 10, Median: 11, Max: 15}},
		{ID: "slow", Seq: 2, Status: "ok", ElapsedMS: ElapsedStats{Avg: 20, Min: 18, Median: 19, Max: 24}},
	}
	res := CompareReports(left, right, 1.5)
	rep := BuildPerfReport(res, 1.5)
	if rep.Total != 2 || rep.LatencyThreshold != 1.5 {
		t.Fatalf("bad header: %+v", rep)
	}
	if len(rep.Statements) != 2 {
		t.Fatalf("want 2 statements, got %d", len(rep.Statements))
	}
	// fast: ratio 12/10=1.2 < 1.5, not flagged; slow: 20/5=4 >= 1.5, flagged.
	if rep.Statements[0].Ratio < 1.19 || rep.Statements[0].Ratio > 1.21 || rep.Statements[0].FlaggedSlower {
		t.Errorf("fast statement wrong: %+v", rep.Statements[0])
	}
	if rep.Statements[1].Ratio != 4 || !rep.Statements[1].FlaggedSlower {
		t.Errorf("slow statement wrong: %+v", rep.Statements[1])
	}
	// All four left/right statistics must be carried through, while the ratio
	// stays anchored on the average (20/5=4), not on min/median/max.
	fast := rep.Statements[0]
	if fast.LeftMS != 10 || fast.LeftMinMS != 8 || fast.LeftMedianMS != 9 || fast.LeftMaxMS != 12 ||
		fast.RightMS != 12 || fast.RightMinMS != 10 || fast.RightMedianMS != 11 || fast.RightMaxMS != 15 {
		t.Errorf("fast statistics not carried through: %+v", fast)
	}
	if rep.FlaggedSlower != 1 {
		t.Errorf("want 1 flagged, got %d", rep.FlaggedSlower)
	}
	for _, s := range rep.Statements {
		if !s.ResultSame {
			t.Errorf("performance report must not change correctness verdict: %+v", s)
		}
	}

	// Threshold 0: ratios still reported, nothing flagged.
	repOff := BuildPerfReport(res, 0)
	if repOff.FlaggedSlower != 0 || repOff.LatencyThreshold != 0 {
		t.Fatalf("threshold 0 should flag nothing: %+v", repOff)
	}
	if repOff.Statements[1].Ratio != 4 {
		t.Errorf("ratio should be present even without a threshold: %+v", repOff.Statements[1])
	}
}

// TestRenderPerfReportCSV checks the on-disk shape is a CSV table with a
// header row and one row per statement, so it opens directly in Excel. It also
// verifies that a note containing a comma is quoted and round-trips intact.
func TestRenderPerfReportCSV(t *testing.T) {
	left := []ReportCase{
		{ID: "q", Seq: 1, Status: "ok", ElapsedMS: ElapsedStats{Avg: 2, Min: 1, Median: 2, Max: 3}},
		{ID: "missing", Seq: 2, Status: "ok"},
	}
	right := []ReportCase{{ID: "q", Seq: 1, Status: "ok", ElapsedMS: ElapsedStats{Avg: 6, Min: 5, Median: 6, Max: 7}}}
	rep := BuildPerfReport(CompareReports(left, right, 2), 2)
	// Force a note with a comma to exercise encoding/csv quoting.
	rep.Statements[0].Note = "偏慢，需复查,slow"

	var buf bytes.Buffer
	if err := RenderPerfReport(&buf, rep); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	if err != nil {
		t.Fatalf("perf report is not valid CSV: %v\n%s", err, buf.String())
	}
	wantHeader := []string{
		"语句ID", "序号",
		"左侧平均毫秒", "左侧最小毫秒", "左侧中值毫秒", "左侧最大毫秒",
		"右侧平均毫秒", "右侧最小毫秒", "右侧中值毫秒", "右侧最大毫秒",
		"耗时比", "结果相同", "标记偏慢", "备注",
	}
	if len(rows) == 0 || !equalStrings(rows[0], wantHeader) {
		t.Fatalf("bad header: got %v, want %v", rows[0], wantHeader)
	}
	if len(rows) != len(rep.Statements)+1 {
		t.Fatalf("want %d data rows, got %d", len(rep.Statements), len(rows)-1)
	}
	// Columns: 0 id, 1 seq, 2..5 left avg/min/median/max, 6..9 right avg/min/median/max,
	// 10 ratio, 11 result_same, 12 flagged, 13 note. First statement: 2->6 avg, ratio 3.
	// Timings are milliseconds, three decimals with thousands separators; ratio stays a
	// dimensionless multiplier with two decimals.
	r1 := rows[1]
	if r1[0] != "q" || r1[1] != "1" {
		t.Errorf("statement id/seq wrong: %v", r1)
	}
	wantLeft := []string{"2.000", "1.000", "2.000", "3.000"}
	wantRight := []string{"6.000", "5.000", "6.000", "7.000"}
	if !equalStrings(r1[2:6], wantLeft) || !equalStrings(r1[6:10], wantRight) {
		t.Errorf("four statistics wrong (ms): left=%v right=%v", r1[2:6], r1[6:10])
	}
	if r1[10] != "3.00" || r1[11] != "是" || r1[12] != "是" || r1[13] != "偏慢，需复查,slow" {
		t.Errorf("ratio/flags/note wrong (comma must round-trip): %v", r1)
	}
	// Second statement is missing on the right: left stats present, right zeroed.
	r2 := rows[2]
	if r2[0] != "missing" || r2[12] != "否" || r2[13] != "右侧缺失" {
		t.Errorf("missing-side row wrong: %v", r2)
	}
	for _, col := range []int{10} { // ratio must still be numeric even when zero
		if _, err := strconv.ParseFloat(r2[col], 64); err != nil {
			t.Errorf("ratio column must be numeric even when zero: %q", r2[col])
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestCompareMinAbsMS verifies the absolute floor filters sub-millisecond
// jitter: a high ratio on a tiny table is not flagged unless the right side
// also reaches the absolute threshold. The ratio itself is always reported.
func TestCompareMinAbsMS(t *testing.T) {
	left := []ReportCase{
		{ID: "jitter", Seq: 1, Status: "ok", Columns: []string{"c"}, Rows: [][]any{{"1"}}, ElapsedMS: ElapsedStats{Avg: 0.1}},
		{ID: "real", Seq: 2, Status: "ok", Columns: []string{"c"}, Rows: [][]any{{"1"}}, ElapsedMS: ElapsedStats{Avg: 10}},
	}
	right := []ReportCase{
		{ID: "jitter", Seq: 1, Status: "ok", Columns: []string{"c"}, Rows: [][]any{{"1"}}, ElapsedMS: ElapsedStats{Avg: 0.5}}, // ratio 5x but 0.5ms
		{ID: "real", Seq: 2, Status: "ok", Columns: []string{"c"}, Rows: [][]any{{"1"}}, ElapsedMS: ElapsedStats{Avg: 40}},    // ratio 4x, 40ms
	}
	opts := CompareOptions{LatencyRatio: 2, MinAbsMS: 5}
	res := CompareReportsWithOptions(left, right, opts)
	rep := BuildPerfReportWithOptions(res, opts)
	if len(rep.Statements) != 2 {
		t.Fatalf("want 2 statements, got %d", len(rep.Statements))
	}
	// jitter: ratio 5 >= 2 but right 0.5ms < 5ms floor -> not flagged.
	if rep.Statements[0].FlaggedSlower || rep.Statements[0].Ratio < 4.9 {
		t.Errorf("jitter should keep ratio but not flag: %+v", rep.Statements[0])
	}
	// real: ratio 4 >= 2 and right 40ms >= 5ms -> flagged.
	if !rep.Statements[1].FlaggedSlower {
		t.Errorf("real should be flagged: %+v", rep.Statements[1])
	}
	if rep.FlaggedSlower != 1 {
		t.Errorf("want 1 flagged, got %d", rep.FlaggedSlower)
	}
	if rep.MinAbsMS != 5 {
		t.Errorf("MinAbsMS not carried: %+v", rep)
	}

	// MinAbsMS=0 is backward-compatible: both high-ratio statements flagged.
	opts0 := CompareOptions{LatencyRatio: 2}
	rep0 := BuildPerfReportWithOptions(CompareReportsWithOptions(left, right, opts0), opts0)
	if rep0.FlaggedSlower != 2 {
		t.Errorf("no floor should flag both: %+v", rep0)
	}
}

// TestDiffKindClassification covers each difference cause produced by the
// comparison core. Same/diff verdicts must be unchanged; only the label differs.
func TestDiffKindClassification(t *testing.T) {
	cols := []string{"id", "name"}
	base := func() ReportCase {
		return ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: cols,
			Rows: [][]any{{"1", "a"}, {"2", "b"}}}
	}

	cases := []struct {
		name string
		l, r ReportCase
		want DiffKind
	}{
		{
			name: "same",
			l:    base(), r: base(), want: DiffKindNone,
		},
		{
			name: "row count",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: cols, Rows: [][]any{{"1", "a"}}},
			want: DiffKindRowCount,
		},
		{
			name: "column count",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: []string{"id"}, Rows: [][]any{{"1"}, {"2"}}},
			want: DiffKindColumnCount,
		},
		{
			name: "header",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: []string{"id", "full_name"}, Rows: [][]any{{"1", "a"}, {"2", "b"}}},
			want: DiffKindHeader,
		},
		{
			name: "cell value",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: cols, Rows: [][]any{{"1", "X"}, {"2", "b"}}},
			want: DiffKindCellValue,
		},
		{
			name: "row order",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", Columns: cols, Rows: [][]any{{"2", "b"}, {"1", "a"}}},
			want: DiffKindRowOrder,
		},
		{
			name: "one sided error",
			l:    base(),
			r:    ReportCase{ID: "q", Seq: 1, Status: "error", Error: "boom"},
			want: DiffKindOneSidedErr,
		},
		{
			name: "digest",
			l:    ReportCase{ID: "q", Seq: 1, Status: "ok", RowsDigest: "aaa"},
			r:    ReportCase{ID: "q", Seq: 1, Status: "ok", RowsDigest: "bbb"},
			want: DiffKindDigest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := CompareReports([]ReportCase{tc.l}, []ReportCase{tc.r}, 0)
			got := res.Entries[0].DiffKind
			if got != tc.want {
				t.Errorf("DiffKind = %q (%s), want %q", got, got.Label(), tc.want)
			}
			if tc.want == DiffKindNone && !res.Entries[0].Same {
				t.Errorf("same case must stay Same")
			}
			if tc.want != DiffKindNone && res.Entries[0].Same {
				t.Errorf("differing case must stay !Same")
			}
			if tc.want != DiffKindNone && res.DiffKinds[tc.want] != 1 {
				t.Errorf("DiffKinds not aggregated: %+v", res.DiffKinds)
			}
		})
	}

	// Missing side classification.
	res := CompareReports([]ReportCase{base()}, nil, 0)
	if res.Entries[0].DiffKind != DiffKindMissing || res.DiffKinds[DiffKindMissing] != 1 {
		t.Errorf("missing-side classification wrong: %+v", res)
	}
}
