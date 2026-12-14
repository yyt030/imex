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
	explainFiltered float64  // EXPLAIN `filtered` percentage; 0 means column absent
	explainCols     []string // when set, override EXPLAIN column labels (e.g. OceanBase EST. ROWS)
	explainErr      error
	explainJSON     []string // when set, FORMAT=JSON EXPLAIN returns these lines in one "Query Plan" column (OceanBase wire shape)
	probeVals       []interface{}
	probeTuples     [][]interface{} // when set, each probe returns a full key tuple
	queries         []string
	onQuery         func(sql string) // optional hook, called before answering any query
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
	if s.f.onQuery != nil {
		s.f.onQuery(s.query)
	}
	trimmed := strings.ToUpper(strings.TrimSpace(s.query))
	if strings.HasPrefix(trimmed, "EXPLAIN") {
		if s.f.explainErr != nil {
			return nil, s.f.explainErr
		}
		// FORMAT=JSON: OceanBase returns one "Query Plan" column whose JSON
		// document is streamed one line per row. Return each configured line as
		// its own row so the fallback reader must join them before parsing.
		if strings.Contains(trimmed, "FORMAT=JSON") && len(s.f.explainJSON) > 0 {
			rows := &probeRowsMulti{cols: []string{"Query Plan"}}
			for _, line := range s.f.explainJSON {
				rows.lines = append(rows.lines, []driver.Value{[]byte(line)})
			}
			return rows, nil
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

// probeRowsMulti yields one row per entry in lines; used to emulate OceanBase
// streaming a FORMAT=JSON document one line at a time through one text column.
type probeRowsMulti struct {
	cols  []string
	lines [][]driver.Value
	idx   int
}

func (r *probeRowsMulti) Columns() []string { return r.cols }
func (r *probeRowsMulti) Close() error      { return nil }
func (r *probeRowsMulti) Next(dest []driver.Value) error {
	if r.idx >= len(r.lines) {
		return io.EOF
	}
	copy(dest, r.lines[r.idx])
	r.idx++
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
		info, []interface{}{int64(100)}, be, 9)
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

func TestBuildProbeQueryFirstProbeNoKeysetGuard(t *testing.T) {
	// The first probe walks from the smallest filtered row via ORDER BY alone:
	// no `key >= MIN` guard, because the planner no longer fetches MIN for this
	// path. WHERE, ORDER BY and LIMIT are all still present.
	p := NewSQLParser()
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	q, err := p.BuildProbeQuery("SELECT * FROM t WHERE status = 1", info, nil, be, 0)
	if err != nil {
		t.Fatalf("BuildProbeQuery: %v", err)
	}
	lower := strings.ToLower(q)
	for _, want := range []string{
		"status",          // user WHERE preserved
		"order by id asc", // keyset ordering drives the walk, no redundant qualifier
		"limit 0, 1",      // off=0
	} {
		if !strings.Contains(lower, want) {
			t.Errorf("first probe missing %q: %s", want, q)
		}
	}
	if strings.Contains(lower, "id >= ") {
		t.Errorf("first probe must not carry a >= MIN guard, got: %s", q)
	}
}

// ---------- end-to-end planner ----------

func TestPlanProbeRangesBoundaryOwnership(t *testing.T) {
	// 1000 rows at a fixed step of 250 => 4 ranges (from the data volume, not
	// from any thread count). Three probed boundaries v0=250, v1=500, v2=750
	// land on the shard to their LEFT. First shard (.., 250] and last (750, ..)
	// have OPEN ends — no MIN/MAX bound is emitted or scanned.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(250), int64(500), int64(750)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t WHERE status = 1", NewSQLParser(), 250, maxShardRanges)
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4", len(ranges))
	}

	type want struct {
		lo, hi  string
		loExcl  bool
		hiIncl  bool
		last    bool
		noLower bool
		noUpper bool
	}
	wants := []want{
		{"", "250", false, true, false, true, false},
		{"250", "500", true, true, false, false, false},
		{"500", "750", true, true, false, false, false},
		{"750", "", true, false, true, false, true},
	}
	for i, r := range ranges {
		w := wants[i]
		if r.NoLower != w.noLower || r.NoUpper != w.noUpper {
			t.Errorf("range %d open ends = (NoLower %v, NoUpper %v), want (%v,%v)", i, r.NoLower, r.NoUpper, w.noLower, w.noUpper)
		}
		if w.lo == "" {
			if r.NoLower {
				continue
			}
			t.Errorf("range %d expected no lower bound", i)
		} else if got := fmt.Sprintf("%v", r.Mins[0]); got != w.lo {
			t.Errorf("range %d lo = %s, want %s", i, got, w.lo)
		}
		if w.hi == "" {
			if r.NoUpper {
				continue
			}
			t.Errorf("range %d expected no upper bound", i)
		} else if got := fmt.Sprintf("%v", r.Maxs[0]); got != w.hi {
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

	// Rendered SQL: middle range is bounded on both sides; the first has NO
	// lower bound and the last has NO upper bound (no MIN/MAX scan).
	p := NewSQLParser()
	q0, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[0])
	if err != nil {
		t.Fatal(err)
	}
	q1, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[1])
	if err != nil {
		t.Fatal(err)
	}
	qLast, err := p.BuildShardedQuery("SELECT * FROM t", info, ranges[3])
	if err != nil {
		t.Fatal(err)
	}
	lower0, lower1, lowerLast := strings.ToLower(q0), strings.ToLower(q1), strings.ToLower(qLast)
	if !strings.Contains(lower0, "id <= 250") {
		t.Errorf("first shard should end at v0: %s", q0)
	}
	if strings.Contains(lower0, "id >= ") {
		t.Errorf("first shard must NOT emit a lower (MIN) bound: %s", q0)
	}
	if !strings.Contains(lower1, "id > 250") || !strings.Contains(lower1, "id <= 500") {
		t.Errorf("middle shard should be (250, 500]: %s", q1)
	}
	if !strings.Contains(lowerLast, "id > 750") {
		t.Errorf("last shard should start past vn-1: %s", qLast)
	}
	if strings.Contains(lowerLast, "id <= ") {
		t.Errorf("last shard must NOT emit an upper (MAX) bound: %s", qLast)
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

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if len(ranges) != 2 {
		t.Fatalf("got %d ranges, want 2 (early stop)", len(ranges))
	}
	if !ranges[0].UpperInclusive || !ranges[0].NoLower {
		t.Errorf("first range should be (.., v1] with an open lower end, got %+v", ranges[0])
	}
	if !ranges[1].IsLast || !ranges[1].NoUpper {
		t.Errorf("last range should be (v1, ..) with an open upper end, got %+v", ranges[1])
	}
}

func TestPlanProbeRangesDegradesOnNoEstimate(t *testing.T) {
	// EXPLAIN yields no usable estimate -> the planner returns nil so the caller
	// degrades to single-threaded. There is no sampler fallback to guess from.
	f := &probeFake{explainErr: errors.New("explain unavailable")}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if ranges != nil {
		t.Fatalf("planner should return nil (single-threaded) after EXPLAIN failed, got %d ranges", len(ranges))
	}
}

func TestPlanProbeRangesDegradesBelowOneStep(t *testing.T) {
	// A result set smaller than one step yields fewer than two ranges; the
	// planner must return nil rather than produce a single shard.
	f := &probeFake{explainRows: 200, probeVals: []interface{}{int64(100)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if ranges != nil {
		t.Fatalf("result below one step should degrade to single-threaded, got %d ranges", len(ranges))
	}
}

func TestPlanProbeRangesDegradesOnUnsupportedEngine(t *testing.T) {
	// An engine whose EXPLAIN shape is unknown cannot supply the row estimate.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(250), int64(500), int64(750)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineDM)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if ranges != nil {
		t.Fatalf("unsupported engine should degrade to single-threaded, got %d ranges", len(ranges))
	}
}

func TestPlanProbeRangesDegradesOnNullableKey(t *testing.T) {
	// A NULL key cannot be reached by a keyset seek; degrade rather than drop rows.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(250), int64(500), int64(750)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	info.Nullable = []bool{true}
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if ranges != nil {
		t.Fatalf("nullable key should degrade to single-threaded, got %d ranges", len(ranges))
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

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 100, maxShardRanges)
	if len(ranges) != 3 {
		t.Fatalf("got %d ranges, want 3", len(ranges))
	}
	if !ranges[0].UpperInclusive || !ranges[0].NoLower {
		t.Errorf("first composite range should be (.., v1] with open lower end, got %+v", ranges[0])
	}
	if !ranges[1].LowerExclusive || !ranges[1].UpperInclusive {
		t.Errorf("middle composite range should be (v1, v2], got %+v", ranges[1])
	}
	if !ranges[2].IsLast || !ranges[2].NoUpper {
		t.Errorf("last composite range should be (v2, ..) with open upper end, got %+v", ranges[2])
	}

	p := NewSQLParser()
	q1, err := p.BuildShardedQueryFor("SELECT * FROM t", info, ranges[1], be)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(q1)
	// Middle shard: (10,100) < (A,B) <= (20,200) via row-value comparison.
	if !strings.Contains(lower, "(a, b) > (10, 100)") || !strings.Contains(lower, "(a, b) <= (20, 200)") {
		t.Errorf("composite middle range SQL wrong: %s", q1)
	}
	// Open ends: first has only `<= (10, 100)`, last only `> (20, 200)`.
	q0, err := p.BuildShardedQueryFor("SELECT * FROM t", info, ranges[0], be)
	if err != nil {
		t.Fatal(err)
	}
	qLast, err := p.BuildShardedQueryFor("SELECT * FROM t", info, ranges[2], be)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(q0), "(a, b) <= (10, 100)") {
		t.Errorf("first composite range SQL wrong: %s", q0)
	}
	if !strings.Contains(strings.ToLower(qLast), "(a, b) > (20, 200)") {
		t.Errorf("last composite range SQL wrong: %s", qLast)
	}
}

func TestPlanProbeRangesStepIsFixed(t *testing.T) {
	// The step is fixed (50 here) regardless of the key span (1..1,000,000):
	// EXPLAIN's filtered count (200) only decides the range count = 200/50 = 4,
	// while every probe seeks in 50-row steps.
	f := &probeFake{explainRows: 200, probeVals: []interface{}{int64(50), int64(100), int64(150)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t WHERE tenant = 7", NewSQLParser(), 50, maxShardRanges)
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4", len(ranges))
	}
	// Each probe's OFFSET is step-1 = 49, independent of the million-row span.
	for _, q := range f.queries {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "EXPLAIN") {
			continue
		}
		if !strings.Contains(strings.ToLower(q), "limit 49, 1") {
			t.Errorf("probe should seek 50 rows at a time (offset 49): %s", q)
		}
	}
}

func TestPlanProbeRangesCountFollowsEstimate(t *testing.T) {
	// Same step (100) but a larger estimate yields more ranges: the data volume
	// decides the range count, not --threads (which is never passed here).
	f := &probeFake{explainRows: 500, probeVals: []interface{}{int64(100), int64(200), int64(300), int64(400)}}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 100, maxShardRanges)
	if len(ranges) != 5 {
		t.Fatalf("got %d ranges, want 5 (ceil(500/100))", len(ranges))
	}
}

func TestPlanProbeRangesCapsCountAndRescalesStep(t *testing.T) {
	// A huge estimate must not produce one range per step (200 here). The count
	// is capped at maxShardRanges, and — critically — the step is recomputed
	// from the capped count. Capping the count alone would leave every row past
	// cap*originalStep in the final shard, turning the guard into severe skew.
	const total = int64(200_000_000)
	f := &probeFake{
		explainRows: total,
		probeVals:   []interface{}{int64(3_125_000), int64(6_250_000), int64(9_375_000)},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), total)
	target := shardTarget{schema: "", table: "t", be: be}

	// step=1M would mean 200 ranges; capped to 64 → effective step =
	// ceil(200M/64) = 3,125,000, so probes seek with offset 3,124,999.
	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 1_000_000, maxShardRanges)
	if len(ranges) < 2 {
		t.Fatalf("got %d ranges, want at least 2", len(ranges))
	}
	if len(ranges) > maxShardRanges {
		t.Fatalf("got %d ranges, exceeds cap %d", len(ranges), maxShardRanges)
	}

	probes := 0
	for _, q := range f.queries {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "EXPLAIN") {
			continue
		}
		probes++
		if !strings.Contains(strings.ToLower(q), "limit 3124999, 1") {
			t.Errorf("probe must use the rescaled step (offset 3124999), got: %s", q)
		}
	}
	if probes == 0 {
		t.Fatal("no probe query was issued")
	}
}

func TestPlanProbeMaxRangesIsConfigurable(t *testing.T) {
	// --max-shard-ranges must actually drive the cap, not just the package
	// constant. With a 1000-row estimate and step 10 the ideal is 100 ranges;
	// capping at 5 must yield 5 ranges and recompute step to ceil(1000/5)=200.
	f := &probeFake{
		explainRows: 1000,
		probeVals:   []interface{}{int64(200), int64(400), int64(600), int64(800)},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), 1000)
	target := shardTarget{table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 10, 5)
	if len(ranges) != 5 {
		t.Fatalf("got %d ranges with --max-shard-ranges=5, want 5", len(ranges))
	}
	probes := 0
	for _, q := range f.queries {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "EXPLAIN") {
			continue
		}
		probes++
		if !strings.Contains(strings.ToLower(q), "limit 199, 1") {
			t.Errorf("probe must use the cap-rescaled step (offset 199), got: %s", q)
		}
	}
	if probes == 0 {
		t.Fatal("no probe query was issued")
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
	// estimate at step=250 and place keyset boundaries into 4 shards, rather
	// than degrading to single-threaded on an unreadable estimate.
	f := &probeFake{
		explainRows: 1000,
		explainCols: []string{"ID", "EST. ROWS", "COST"},
		probeVals:   []interface{}{int64(250), int64(500), int64(750)},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4 (OceanBase EST. ROWS should drive the probe)", len(ranges))
	}
	// step=250 => every keyset probe seeks with offset step-1 = 249.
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

func TestExplainRowCountFallbackToJSON(t *testing.T) {
	// OceanBase tabular EXPLAIN returns one opaque `Query Plan` column that the
	// column reader cannot use; the FORMAT=JSON fallback must then join the
	// streamed document lines and read the root EST.ROWS.
	t.Run("tabular unreadable, JSON has EST.ROWS", func(t *testing.T) {
		f := &probeFake{
			explainCols: []string{"Query Plan"}, // single opaque column -> no rows/estrows match
			explainJSON: []string{
				`{`,
				`  "ID":0,`,
				`  "OPERATOR":"TABLE RANGE SCAN",`,
				`  "EST.ROWS":500000,`,
				`  "EST.TIME(us)":13`,
				`}`,
			},
		}
		db := newProbeDB(t, f)
		got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t WHERE x>1")
		if !ok {
			t.Fatal("explainRowCount returned false; expected JSON fallback to succeed")
		}
		if got != 500000 {
			t.Errorf("explainRowCount = %d, want 500000", got)
		}
		// Both a tabular EXPLAIN and a FORMAT=JSON EXPLAIN must have been issued.
		var sawTabular, sawJSON bool
		for _, q := range f.queries {
			u := strings.ToUpper(q)
			if strings.Contains(u, "FORMAT=JSON") {
				sawJSON = true
			} else if strings.Contains(u, "EXPLAIN") {
				sawTabular = true
			}
		}
		if !sawTabular || !sawJSON {
			t.Errorf("expected tabular then JSON attempt; tabular=%v json=%v queries=%v", sawTabular, sawJSON, f.queries)
		}
	})

	t.Run("JSON without EST.ROWS degrades", func(t *testing.T) {
		f := &probeFake{
			explainCols: []string{"Query Plan"},
			explainJSON: []string{
				`{`,
				`  "ID":0,`,
				`  "OPERATOR":"TABLE SCAN"`,
				`}`,
			},
		}
		db := newProbeDB(t, f)
		got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t")
		if ok || got != 0 {
			t.Errorf("explainRowCount = (%d,%v), want (0,false) when JSON has no EST.ROWS", got, ok)
		}
	})

	t.Run("malformed JSON degrades", func(t *testing.T) {
		f := &probeFake{
			explainCols: []string{"Query Plan"},
			explainJSON: []string{`{`, `"EST.ROWS":`, `not-json`},
		}
		db := newProbeDB(t, f)
		if got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t"); ok || got != 0 {
			t.Errorf("explainRowCount = (%d,%v), want (0,false) on malformed JSON", got, ok)
		}
	})

	t.Run("EST.ROWS zero degrades", func(t *testing.T) {
		f := &probeFake{
			explainCols: []string{"Query Plan"},
			explainJSON: []string{`{`, `"EST.ROWS":0`, `}`},
		}
		db := newProbeDB(t, f)
		if got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t"); ok || got != 0 {
			t.Errorf("explainRowCount = (%d,%v), want (0,false) when EST.ROWS is 0", got, ok)
		}
	})
}

func TestExplainRowCountPrefersTabularOnMySQL(t *testing.T) {
	// A stock MySQL/MariaDB must stay on the tabular path: no FORMAT=JSON
	// statement is ever issued, so their different JSON schema is untouched.
	f := &probeFake{explainRows: 900, explainJSON: []string{`{"EST.ROWS":1}`}}
	db := newProbeDB(t, f)
	got, ok := explainRowCount(db, backend.Must(backend.EngineMySQL), "SELECT * FROM t")
	if !ok || got != 900 {
		t.Fatalf("explainRowCount = (%d,%v), want (900,true) from tabular path", got, ok)
	}
	for _, q := range f.queries {
		if strings.Contains(strings.ToUpper(q), "FORMAT=JSON") {
			t.Errorf("FORMAT=JSON issued for a readable tabular EXPLAIN: %v", f.queries)
		}
	}
}

func TestPlanProbeRangesOceanBaseJSONFallback(t *testing.T) {
	// End-to-end: OceanBase's unreadable tabular EXPLAIN + FORMAT=JSON plan must
	// drive the keyset probe into shards instead of degrading to single-threaded.
	f := &probeFake{
		explainCols: []string{"Query Plan"},
		explainJSON: []string{`{`, `"EST.ROWS":1000`, `}`},
		probeVals:   []interface{}{int64(250), int64(500), int64(750)},
	}
	db := newProbeDB(t, f)
	be := backend.Must(backend.EngineMySQL)
	info := keyInfo("bigint", true, int64(1), int64(1000))
	target := shardTarget{schema: "", table: "t", be: be}

	ranges := planShardRangesWithQuery(db, be, target, info, "SELECT * FROM t", NewSQLParser(), 250, maxShardRanges)
	if len(ranges) != 4 {
		t.Fatalf("got %d ranges, want 4 via JSON fallback", len(ranges))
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

// ---------- streaming producer: byte identity with the batch planner ----------

// The streaming planner emits each range the instant its boundary is known so
// export can overlap the next probe. It MUST produce byte-identical shard SQL
// to the batch planner for the same boundaries — otherwise a parallel export
// would differ from itself depending on timing. This pins that invariant.
func TestStreamProbeRangesByteIdenticalToBatch(t *testing.T) {
	info := keyInfo("bigint", true, int64(1), int64(1000000))
	be := backend.Must(backend.EngineMySQL)
	p := NewSQLParser()
	plan := &probePlan{numRanges: 4, step: 250, total: 1000}
	bounds := [][]interface{}{{int64(250)}, {int64(500)}, {int64(750)}}

	batch := rangesFromProbeBounds(info, bounds)

	// firstBoundary was probed synchronously by the caller; producer only
	// discovers the later boundaries.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(500), int64(750)}}
	db := newProbeDB(t, f)
	var stream []ShardRange
	n := streamProbeRanges(context.Background(), db, p, "SELECT * FROM t", be, info, plan,
		[]interface{}{int64(250)}, func(idx int, r ShardRange) { stream = append(stream, r) })
	if n != len(batch) {
		t.Fatalf("stream emitted %d ranges, batch built %d", n, len(batch))
	}
	for i := range batch {
		qs, err := p.BuildShardedQueryFor("SELECT * FROM t", info, stream[i], be)
		if err != nil {
			t.Fatal(err)
		}
		qb, err := p.BuildShardedQueryFor("SELECT * FROM t", info, batch[i], be)
		if err != nil {
			t.Fatal(err)
		}
		if qs != qb {
			t.Errorf("range %d SQL differs:\n stream: %s\n batch : %s", i, qs, qb)
		}
	}
}

// When probing stops early (result set smaller than the estimate), the
// stream must still close the key space with an open tail, exactly as the
// batch path does — no rows are lost past the last boundary found.
func TestStreamProbeRangesEarlyStopKeepsOpenTail(t *testing.T) {
	info := keyInfo("bigint", true, int64(1), int64(1000000))
	be := backend.Must(backend.EngineMySQL)
	p := NewSQLParser()
	plan := &probePlan{numRanges: 8, step: 125, total: 1000}
	// Only one later boundary available; the next probe returns no row.
	f := &probeFake{explainRows: 1000, probeVals: []interface{}{int64(250)}}
	db := newProbeDB(t, f)
	var got []ShardRange
	n := streamProbeRanges(context.Background(), db, p, "SELECT * FROM t", be, info, plan,
		[]interface{}{int64(125)}, func(idx int, r ShardRange) { got = append(got, r) })
	if n != 3 {
		t.Fatalf("want 3 ranges (first + one middle + tail), got %d", n)
	}
	tail := got[2]
	if !tail.IsLast || !tail.NoUpper || !tail.LowerExclusive {
		t.Errorf("tail must be open-ended (IsLast, NoUpper, LowerExclusive): %+v", tail)
	}
	if fmt.Sprintf("%v", tail.Mins[0]) != "250" {
		t.Errorf("tail lower bound = %v, want 250", tail.Mins[0])
	}
}

// The producer must emit each range BEFORE probing the next boundary, so a
// worker can start exporting range i while boundary i+1 is still being found.
// This test observes the interleaving: at the moment the k-th later probe runs,
// at least k ranges must already have been emitted (range 0 + k-1 middles).
func TestStreamProbeRangesOverlapsEmitWithNextProbe(t *testing.T) {
	info := keyInfo("bigint", true, int64(1), int64(1000000))
	be := backend.Must(backend.EngineMySQL)
	p := NewSQLParser()
	plan := &probePlan{numRanges: 5, step: 200, total: 1000}

	var emitted int
	probeSeenAtEmit := []int{}
	f := &probeFake{
		explainRows: 1000,
		probeVals:   []interface{}{int64(400), int64(600), int64(800), int64(1000)},
	}
	f.onQuery = func(sql string) {
		trimmed := strings.ToUpper(strings.TrimSpace(sql))
		if strings.HasPrefix(trimmed, "EXPLAIN") {
			return
		}
		// A keyset probe is running; record how many ranges were emitted so far.
		probeSeenAtEmit = append(probeSeenAtEmit, emitted)
	}
	db := newProbeDB(t, f)

	n := streamProbeRanges(context.Background(), db, p, "SELECT * FROM t", be, info, plan,
		[]interface{}{int64(200)}, func(idx int, r ShardRange) { emitted++ })

	// numRanges-2 later probes (plan.numRanges=5 -> 3): probe i runs after
	// range i has been emitted (range 0 first, then one per probe). If emit
	// were deferred until all probes finished, every recorded value would be 0.
	if len(probeSeenAtEmit) != plan.numRanges-2 {
		t.Fatalf("want %d probe observations, got %d", plan.numRanges-2, len(probeSeenAtEmit))
	}
	for i, seen := range probeSeenAtEmit {
		want := i + 1 // at least i+1 ranges emitted before this probe
		if seen < want {
			t.Errorf("probe %d saw %d emitted ranges, want >= %d — emit is not overlapping probing", i+1, seen, want)
		}
	}
	if n != plan.numRanges {
		t.Errorf("want %d ranges, got %d", plan.numRanges, n)
	}
}
