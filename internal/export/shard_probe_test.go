package export

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
)

// ---------- fake driver: answers EXPLAIN and keyset probes by query shape ----------

type probeFake struct {
	explainRows     int64
	explainFiltered float64 // EXPLAIN `filtered` percentage; 0 means column absent
	explainCols     []string // when set, override EXPLAIN column labels (e.g. OceanBase EST. ROWS)
	explainErr      error
	probeVals       []interface{}
	probeTuples     [][]interface{} // when set, each probe returns a full key tuple
	queries         []string
}

func (f *probeFake) take() ([]interface{}, bool) {
	if len(f.probeTuples) > 0 {
		v := f.probeTuples[0]
		f.probeTuples = f.probeTuples[1:]
		return v, true
	}
	if len(f.probeVals) == 0 {
		return nil, false
	}
	v := []interface{}{f.probeVals[0]}
	f.probeVals = f.probeVals[1:]
	return v, true
}

type probeConnector struct{ f *probeFake }

func (c probeConnector) Connect(context.Context) (driver.Conn, error) {
	return &probeConn{f: c.f}, nil
}
func (c probeConnector) Driver() driver.Driver { return probeDriver{} }

type probeDriver struct{}

func (probeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("probe fake: dial through the connector")
}

type probeConn struct{ f *probeFake }

func (c *probeConn) Prepare(query string) (driver.Stmt, error) {
	return &probeStmt{f: c.f, query: query}, nil
}
func (c *probeConn) Close() error { return nil }
func (c *probeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("probe fake: no transactions")
}

type probeStmt struct {
	f     *probeFake
	query string
}

func (s *probeStmt) Close() error  { return nil }
func (s *probeStmt) NumInput() int { return -1 }
func (s *probeStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("probe fake: exec is not supported")
}
func (s *probeStmt) Query([]driver.Value) (driver.Rows, error) {
	s.f.queries = append(s.f.queries, s.query)
	trimmed := strings.ToUpper(strings.TrimSpace(s.query))
	if strings.HasPrefix(trimmed, "EXPLAIN") {
		if s.f.explainErr != nil {
			return nil, s.f.explainErr
		}
		if len(s.f.explainCols) > 0 {
			cols := s.f.explainCols
			row := make([]driver.Value, len(cols))
			for i, c := range cols {
				switch {
				case strings.EqualFold(strings.TrimSpace(c), "filtered"):
					row[i] = s.f.explainFiltered
				case strings.Contains(strings.ToLower(c), "rows"):
					row[i] = s.f.explainRows
				default:
					row[i] = "x"
				}
			}
			return &probeRows{cols: cols, row: row}, nil
		}
		if s.f.explainFiltered > 0 {
			return &probeRows{cols: []string{"rows", "filtered"},
				row: []driver.Value{s.f.explainRows, s.f.explainFiltered}}, nil
		}
		return &probeRows{cols: []string{"rows"}, row: []driver.Value{s.f.explainRows}}, nil
	}
	vals, ok := s.f.take()
	if !ok {
		return &probeRows{}, nil
	}
	cols := make([]string, len(vals))
	row := make([]driver.Value, len(vals))
	for i, v := range vals {
		cols[i] = fmt.Sprintf("col%d", i)
		row[i] = v
	}
	return &probeRows{cols: cols, row: row}, nil
}

type probeRows struct {
	cols []string
	row  []driver.Value
	done bool
}

func (r *probeRows) Columns() []string {
	if len(r.cols) == 0 {
		return []string{"id"}
	}
	return r.cols
}
func (r *probeRows) Close() error { return nil }
func (r *probeRows) Next(dest []driver.Value) error {
	if r.done || len(r.row) == 0 {
		return io.EOF
	}
	r.done = true
	copy(dest, r.row)
	return nil
}

func newProbeDB(t *testing.T, f *probeFake) *sql.DB {
	t.Helper()
	db := sql.OpenDB(probeConnector{f: f})
	t.Cleanup(func() { db.Close() })
	return db
}

// ---------- EXPLAIN row value parsing ----------

func TestExplainRowsValue(t *testing.T) {
	cases := []struct {
		name string
		in   interface{}
		want int64
		ok   bool
	}{
		{"text bytes", []byte("12345"), 12345, true},
		{"text bytes padded", []byte(" 99 "), 99, true},
		{"string", "1000", 1000, true},
		{"int64", int64(500), 500, true},
		{"int", 7, 7, true},
		{"int32", int32(11), 11, true},
		{"uint64", uint64(1032785), 1032785, true}, // go-sql-driver EXPLAIN rows
		{"uint", uint(13), 13, true},
		{"uint32", uint32(17), 17, true},
		{"uint64 overflow", uint64(math.MaxInt64) + 1, 0, false},
		{"float", float64(42), 42, true},
		{"zero", []byte("0"), 0, false},
		{"negative", []byte("-1"), -1, false},
		{"garbage", []byte("n/a"), 0, false},
		{"nil", nil, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := explainRowsValue(tc.in)
			if got != tc.want || ok != tc.ok {
				t.Errorf("explainRowsValue(%v) = (%d,%v), want (%d,%v)", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// ---------- probe query construction ----------

func TestBuildProbeQueryPreservesWhereAndAlias(t *testing.T) {
	p := NewSQLParser()
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))

	q, err := p.BuildProbeQuery(
		"SELECT id, name FROM users AS u WHERE u.status = 1 AND u.age > 18",
		info, []interface{}{int64(100)}, false, be, 9)
	if err != nil {
		t.Fatalf("BuildProbeQuery: %v", err)
	}
	// vitess lowercases keywords, backtick-quotes reserved words and renders
	// LIMIT as `limit <off>, <count>`; match the semantics, not the spelling.
	lower := strings.ToLower(q)
	for _, want := range []string{
		"status",            // first user predicate preserved (status is reserved -> backticked)
		"age > 18",          // second user predicate preserved
		"u.id > 100",        // keyset condition, qualified with the alias
		"order by u.id asc", // keyset ordering
		"limit 9, 1",        // c-1 offset
	} {
		if !strings.Contains(lower, want) {
			t.Errorf("probe query missing %q:\n%s", want, q)
		}
	}
	if strings.Contains(lower, "name") {
		t.Errorf("probe query should project only the shard key, got: %s", q)
	}
}

func TestBuildProbeQueryFirstProbeInclusive(t *testing.T) {
	p := NewSQLParser()
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	q, err := p.BuildProbeQuery("SELECT * FROM t", info, []interface{}{int64(1)}, true, be, 0)
	if err != nil {
		t.Fatalf("BuildProbeQuery: %v", err)
	}
	if !strings.Contains(q, "id >= 1") {
		t.Errorf("first probe must use >= on the MIN sentinel, got: %s", q)
	}
}

// ---------- end-to-end planner ----------

func TestPlanProbeRangesBoundaryOwnership(t *testing.T) {
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(250), int64(500), int64(750)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 4, "SELECT * FROM t WHERE status = 1", NewSQLParser())
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4", len(ranges))
	}

	// Boundaries belong to the shard on their LEFT: first <= v1, middle
	// (v[i-1], v[i]], last (vm, ..).
	type want struct {
		lo, hi string
		loExcl bool
		hiIncl bool
		last   bool
	}
	wants := []want{
		{"1", "250", false, true, false},
		{"250", "500", true, true, false},
		{"500", "750", true, true, false},
		{"750", "1000", true, false, true},
	}
	for i, r := range ranges {
		w := wants[i]
		if got := fmt.Sprintf("%v", r.Mins[0]); got != w.lo {
			t.Errorf("range %d lo = %s, want %s", i, got, w.lo)
		}
		if got := fmt.Sprintf("%v", r.Maxs[0]); got != w.hi {
			t.Errorf("range %d hi = %s, want %s", i, got, w.hi)
		}
		if r.LowerExclusive != w.loExcl {
			t.Errorf("range %d LowerExclusive = %v, want %v", i, r.LowerExclusive, w.loExcl)
		}
		if r.UpperInclusive != w.hiIncl {
			t.Errorf("range %d UpperInclusive = %v, want %v", i, r.UpperInclusive, w.hiIncl)
		}
		if r.IsLast != w.last {
			t.Errorf("range %d IsLast = %v, want %v", i, r.IsLast, w.last)
		}
	}

	// The rendered SQL must reflect the half-open semantics.
	// vitess qualifies the key with the table alias (`t.id`) and lowercases;
	// check each bound operator separately so the qualifier does not interfere.
	p := NewSQLParser()
	assertBounds := func(label, sql string, loFrag, hiFrag string) {
		lowerSQL := strings.ToLower(sql)
		if !strings.Contains(lowerSQL, loFrag) || !strings.Contains(lowerSQL, hiFrag) {
			t.Errorf("%s SQL missing %q / %q: %s", label, loFrag, hiFrag, sql)
		}
	}
	q0, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[0])
	if err != nil {
		t.Fatal(err)
	}
	assertBounds("first", q0, "id >= 1", "id <= 250")
	q1, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[1])
	if err != nil {
		t.Fatal(err)
	}
	assertBounds("middle", q1, "id > 250", "id <= 500")
	qLast, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[3])
	if err != nil {
		t.Fatal(err)
	}
	assertBounds("last", qLast, "id > 750", "id <= 1000")
	// The distinguishing detail between old (right-owned) and new (left-owned)
	// semantics: the FIRST shard now closes its top with <= (old used <).
	if strings.Contains(strings.ToLower(q0), "id < 250") {
		t.Errorf("first shard must use <= on its top bound (boundary owned on the left): %s", q0)
	}

	// Every probe carried the user's WHERE: each query after EXPLAIN must
	// contain the predicate (status is a reserved word -> backticked, lowercased).
	explains := 0
	for _, q := range f.queries {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "EXPLAIN") {
			explains++
			continue
		}
		if !strings.Contains(strings.ToLower(q), "status") {
			t.Errorf("probe did not carry the user WHERE:\n%s", q)
		}
	}
	if explains != 1 {
		t.Errorf("expected exactly 1 EXPLAIN, got %d", explains)
	}
}

func TestPlanProbeRangesEarlyStop(t *testing.T) {
	// EXPLAIN overestimates: only one boundary is found, so the planner emits
	// two ranges (first and last) rather than four.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(400)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 4, "SELECT * FROM t", NewSQLParser())
	if len(ranges) != 2 {
		t.Fatalf("got %d ranges, want 2 (early stop)", len(ranges))
	}
	if !ranges[0].UpperInclusive || ranges[0].LowerExclusive {
		t.Errorf("first range should be (.., v1], got %+v", ranges[0])
	}
	if !ranges[1].IsLast || !ranges[1].LowerExclusive {
		t.Errorf("last range should be (v1, ..), got %+v", ranges[1])
	}
}

func TestPlanProbeRangesFallsBackOnNoRows(t *testing.T) {
	// EXPLAIN yields no usable estimate -> the planner must fall back to the
	// existing sampler (which reads TABLE_ROWS), not return nothing.
	f := &probeFake{explainErr: errors.New("explain unavailable")}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 4, "SELECT * FROM t", NewSQLParser())
	// No TABLE_ROWS support in this fake, so the sampler also falls back to
	// equal-width ranges — a non-empty result proves the chain did not break.
	if len(ranges) == 0 {
		t.Fatal("planner returned no ranges after EXPLAIN failed")
	}
}

func TestProbePlannerSupported(t *testing.T) {
	if !probePlannerSupported(backend.Must(backend.EngineMySQL)) {
		t.Error("MySQL should be supported")
	}
	if !probePlannerSupported(backend.Must(backend.EnginePG)) {
		t.Error("PostgreSQL should be supported")
	}
	if probePlannerSupported(backend.Must(backend.EngineDM)) {
		t.Error("Dameng should not be supported until its EXPLAIN shape is measured")
	}
	if probePlannerSupported(nil) {
		t.Error("nil backend should not be supported")
	}
}

func TestPlanProbeRangesCompositeKey(t *testing.T) {
	// Composite (A,B) key: each probed boundary is a full tuple, and the
	// left-owned range renders it as a row-value comparison with the correct
	// per-side inclusivity.
	f := &probeFake{
		explainRows: 300,
		probeTuples: [][]interface{}{
			{int64(10), int64(100)},
			{int64(20), int64(200)},
		},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := &ShardInfo{
		Columns:     []string{"A", "B"},
		ColumnTypes: []string{"bigint", "bigint"},
		Mins:        []interface{}{int64(1), int64(1)},
		Maxs:        []interface{}{int64(30), int64(300)},
		IsNumeric:   []bool{true, true},
	}
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 3, "SELECT * FROM t", NewSQLParser())
	if len(ranges) != 3 {
		t.Fatalf("got %d ranges, want 3", len(ranges))
	}
	if !ranges[0].UpperInclusive || ranges[0].LowerExclusive {
		t.Errorf("first composite range should be (.., v1], got %+v", ranges[0])
	}
	if !ranges[1].LowerExclusive || !ranges[1].UpperInclusive {
		t.Errorf("middle composite range should be (v1, v2], got %+v", ranges[1])
	}
	if !ranges[2].IsLast || !ranges[2].LowerExclusive {
		t.Errorf("last composite range should be (v2, ..), got %+v", ranges[2])
	}

	p := NewSQLParser()
	q1, err := p.BuildShardedQueryFor("SELECT * FROM t", info, ranges[1], be)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(q1)
	// Middle shard: (10,100) < (A,B) <= (20,200) via row-value comparison.
	if !strings.Contains(lower, "(t.a, t.b) > (10, 100)") || !strings.Contains(lower, "(t.a, t.b) <= (20, 200)") {
		t.Errorf("composite middle range SQL wrong: %s", q1)
	}
}

func TestPlanProbeRangesFilteredEstimateDrivesChunkSize(t *testing.T) {
	// The core value over the table-statistics sampler: EXPLAIN reports the
	// filtered count (200), so c=50 and probes seek in 50-row steps, not the
	// full table's row count.
	f := &probeFake{explainRows: 200, probeVals: []interface{}{int64(50), int64(100), int64(150)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 4, "SELECT * FROM t WHERE tenant = 7", NewSQLParser())
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4", len(ranges))
	}
	// Each probe's OFFSET must be c-1 = 49, proving the estimate came from
	// EXPLAIN and not the million-row key span.
	for _, q := range f.queries {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "EXPLAIN") {
			continue
		}
		if !strings.Contains(strings.ToLower(q), "limit 49, 1") {
			t.Errorf("probe should seek 50 rows at a time (offset 49): %s", q)
		}
	}
}

func TestNormalizeExplainColumn(t *testing.T) {
	cases := map[string]string{
		"rows":       "rows",
		"Rows":       "rows",
		" ROWS ":     "rows",
		"EST. ROWS":  "estrows",
		"EST.ROWS":   "estrows",
		"est_rows":   "estrows",
		"Est. Rows":  "estrows",
		"filtered":   "filtered",
		" Filtered ": "filtered",
	}
	for in, want := range cases {
		if got := normalizeExplainColumn(in); got != want {
			t.Errorf("normalizeExplainColumn(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExplainRowCountColumnsDialectSpelling(t *testing.T) {
	// OceanBase MySQL mode names the estimate `EST. ROWS` (or `EST.ROWS`);
	// it is already an output-row estimate, so `filtered` must NOT be applied.
	// MySQL's `rows` remains a scanned-row count multiplied by `filtered`.
	cases := []struct {
		name     string
		cols     []string
		rows     int64
		filtered float64
		want     int64
	}{
		{"MySQL rows+filtered", []string{"id", "rows", "filtered"}, 1000000, 10, 100000},
		{"OceanBase EST. ROWS", []string{"ID", "EST. TIME", "EST. ROWS", "COST"}, 1000000, 0, 1000000},
		{"OceanBase EST.ROWS", []string{"ID", "EST.ROWS", "COST"}, 500000, 0, 500000},
		{"OceanBase est. rows lower", []string{"id", "est. rows"}, 42, 0, 42},
		{"OceanBase est_rows", []string{"id", "est_rows"}, 99, 0, 99},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &probeFake{explainRows: tc.rows, explainFiltered: tc.filtered, explainCols: tc.cols}
			db := newProbeDB(t, f)
			got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t")
			if !ok {
				t.Fatal("explainRowCount returned false")
			}
			if got != tc.want {
				t.Errorf("explainRowCount = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPlanProbeRangesOceanBaseESTRows(t *testing.T) {
	// Regression: with OceanBase's EST. ROWS label the probe must recognize the
	// estimate, place keyset boundaries and produce 4 shards — not fall back to
	// the sampler that produced a single range and the `only 1 shard range` WARN.
	f := &probeFake{
		explainRows: 1000,
		explainCols: []string{"ID", "EST. ROWS", "COST"},
		probeVals:   []interface{}{int64(250), int64(500), int64(750)},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, 4, "SELECT * FROM t", NewSQLParser())
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4 (OceanBase EST. ROWS should drive the probe)", len(ranges))
	}
	// c = 1000/4 = 250, so every keyset probe seeks with offset c-1 = 249.
	// The sampler fallback never emits this query shape.
	probeSeen := false
	for _, q := range f.queries {
		if strings.Contains(strings.ToLower(q), "limit 249, 1") {
			probeSeen = true
		}
	}
	if !probeSeen {
		t.Errorf("keyset probe did not run; queries: %v", f.queries)
	}
}

func TestExplainRowCountAppliesFiltered(t *testing.T) {
	// MySQL's EXPLAIN `rows` is scanned rows, not returned rows. With a
	// selective WHERE (rows=1_000_000, filtered=10%) the estimate must be
	// 100_000, otherwise c is 10x too big and the first keyset probe seeks
	// past the end of the result set.
	cases := []struct {
		name     string
		rows     int64
		filtered float64
		want     int64
	}{
		{"no filtered column", 1000, 0, 1000},
		{"filtered 100", 1000, 100, 1000},
		{"filtered 33.33", 1032785, 33.33, 344227},
		{"filtered 1", 100000, 1, 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &probeFake{explainRows: tc.rows, explainFiltered: tc.filtered}
			db := newProbeDB(t, f)
			got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t WHERE x=1")
			if !ok {
				t.Fatal("explainRowCount returned false")
			}
			if got != tc.want {
				t.Errorf("explainRowCount = %d, want %d", got, tc.want)
			}
		})
	}
}
