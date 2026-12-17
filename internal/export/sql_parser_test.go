package export

import (
	"strings"
	"testing"

	"github.com/imex/internal/backend"
)

func TestSplitLeadingOptimizerHint(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		wantHint string
		wantRest string
	}{
		{
			name:     "leading hint before select",
			query:    "/*+ parallel(8) */ SELECT * FROM t",
			wantHint: "/*+ parallel(8) */",
			wantRest: " SELECT * FROM t",
		},
		{
			name:     "leading hint with whitespace",
			query:    "   /*+ QUERY_TIMEOUT(3000000000) */ select 1",
			wantHint: "/*+ QUERY_TIMEOUT(3000000000) */",
			wantRest: " select 1",
		},
		{
			name:     "hint after select keyword is not leading",
			query:    "SELECT /*+ parallel(8) */ * FROM t",
			wantHint: "",
			wantRest: "SELECT /*+ parallel(8) */ * FROM t",
		},
		{
			name:     "no hint",
			query:    "SELECT * FROM t",
			wantHint: "",
			wantRest: "SELECT * FROM t",
		},
		{
			name:     "unterminated hint block",
			query:    "/*+ parallel(8) SELECT * FROM t",
			wantHint: "",
			wantRest: "/*+ parallel(8) SELECT * FROM t",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hint, rest := splitLeadingOptimizerHint(tt.query)
			if hint != tt.wantHint {
				t.Errorf("hint = %q, want %q", hint, tt.wantHint)
			}
			if rest != tt.wantRest {
				t.Errorf("rest = %q, want %q", rest, tt.wantRest)
			}
		})
	}
}

func TestBuildShardedQuery_PreservesLeadingHint(t *testing.T) {
	p := NewSQLParser()
	shard := &ShardInfo{Columns: []string{"id"}}
	rng := ShardRange{
		Mins:   []interface{}{int64(0)},
		Maxs:   []interface{}{int64(100)},
		IsLast: true,
	}

	q := "/*+ parallel(8) */ SELECT * FROM t"
	out, err := p.BuildShardedQuery(q, shard, rng)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(out, "/*+ parallel(8) */") {
		t.Errorf("leading hint dropped: %q", out)
	}
	if !strings.Contains(out, "id >= 0") || !strings.Contains(out, "id <= 100") {
		t.Errorf("shard condition not injected: %q", out)
	}
	if strings.Contains(out, "t.id") {
		t.Errorf("single-table query must not carry a redundant table qualifier: %q", out)
	}
}

func TestBuildShardedQuery_PreservesInlineHint(t *testing.T) {
	p := NewSQLParser()
	shard := &ShardInfo{Columns: []string{"id"}}
	rng := ShardRange{Mins: []interface{}{int64(0)}, Maxs: []interface{}{int64(100)}, IsLast: true}

	q := "SELECT /*+ QUERY_TIMEOUT(3000000000) */ * FROM t"
	out, err := p.BuildShardedQuery(q, shard, rng)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "/*+ QUERY_TIMEOUT(3000000000) */") {
		t.Errorf("inline hint dropped: %q", out)
	}
}

// Exact BIGINT boundaries must be emitted as integer literals, not float
// approximations: `%f` formatting would turn 9007199254740999 into
// 9007199254740998.000000 and silently narrow the shard.
func TestBuildShardedQuery_ExactBigIntBoundary(t *testing.T) {
	p := NewSQLParser()
	shard := &ShardInfo{Columns: []string{"id"}}
	rng := ShardRange{
		Mins:   []interface{}{shardBoundary("9007199254740993")},
		Maxs:   []interface{}{shardBoundary("9007199254740999")},
		IsLast: true,
	}

	out, err := p.BuildShardedQuery("SELECT * FROM t", shard, rng)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "9007199254740993") || !strings.Contains(out, "9007199254740999") {
		t.Fatalf("boundaries were not preserved exactly: %q", out)
	}
	if strings.Contains(out, "e+") || strings.Contains(out, ".000000") {
		t.Fatalf("boundary rendered as a float: %q", out)
	}
}

func TestBuildShardedQuery_DecimalBoundaryStaysNumeric(t *testing.T) {
	p := NewSQLParser()
	shard := &ShardInfo{Columns: []string{"price"}}
	rng := ShardRange{
		Mins: []interface{}{shardBoundary("0.1")},
		Maxs: []interface{}{shardBoundary("0.366666666666666666666666666667")},
	}

	out, err := p.BuildShardedQuery("SELECT * FROM t", shard, rng)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "0.366666666666666666666666666667") {
		t.Fatalf("decimal boundary missing: %q", out)
	}
	if strings.Contains(out, "'0.366") {
		t.Fatalf("decimal boundary was quoted as a string: %q", out)
	}
}

func TestSQLParser_SimpleTableName(t *testing.T) {
	p := NewSQLParser()

	t.Run("accepts single-table queries", func(t *testing.T) {
		cases := map[string]string{
			"SELECT * FROM users": "users",
			// A schema-qualified query must yield the bare table name: the dump
			// stamps this string into CREATE/INSERT/LOCK and matches it against
			// information_schema, and carrying "db.users" through is what made the
			// connection's own database get prefixed twice (Error 1146). The
			// qualifier is retrieved separately via ExtractTableRef.
			"SELECT id FROM `db`.`users`":                "users",
			"SELECT * FROM users u WHERE u.id = 1":       "users",
			"SELECT * FROM users WHERE a > 1 ORDER BY a": "users",
		}
		for query, want := range cases {
			got, err := p.SimpleTableName(query)
			if err != nil {
				t.Errorf("SimpleTableName(%q) error = %v", query, err)
				continue
			}
			if got != want {
				t.Errorf("SimpleTableName(%q) = %q, want %q", query, got, want)
			}
		}
		// A FROM-less SELECT parses against the implicit DUAL table.
		if got, err := p.SimpleTableName("SELECT 1"); err != nil || got != "dual" {
			t.Errorf("SimpleTableName(%q) = %q, %v, want %q, nil", "SELECT 1", got, err, "dual")
		}
	})

	t.Run("rejects non single-table queries", func(t *testing.T) {
		queries := []string{
			"SELECT * FROM a JOIN b ON a.id = b.id",
			"SELECT * FROM a LEFT JOIN b ON a.id = b.id",
			"SELECT * FROM a, b",
			"SELECT * FROM (SELECT * FROM users) t",
			"WITH c AS (SELECT 1) SELECT * FROM c",
			"UPDATE users SET a = 1",
		}
		for _, query := range queries {
			name, err := p.SimpleTableName(query)
			if err == nil {
				t.Errorf("SimpleTableName(%q) = %q, want error", query, name)
				continue
			}
			if !strings.Contains(err.Error(), "--format del") {
				t.Errorf("SimpleTableName(%q) error = %v, want alternative format hint", query, err)
			}
		}
	})
}

// TestSQLParser_ExtractTableRef pins the schema/name split used to look a table
// up for SHOW CREATE without re-qualifying the emitted dump.
func TestSQLParser_ExtractTableRef(t *testing.T) {
	p := NewSQLParser()
	cases := []struct {
		query      string
		wantSchema string
		wantName   string
	}{
		{"SELECT * FROM users", "", "users"},
		{"SELECT id FROM `db`.`users`", "db", "users"},
		{"SELECT * FROM mysqldump_test.t AS x", "mysqldump_test", "t"},
	}
	for _, tc := range cases {
		schema, name, err := p.ExtractTableRef(tc.query)
		if err != nil {
			t.Errorf("ExtractTableRef(%q) error = %v", tc.query, err)
			continue
		}
		if schema != tc.wantSchema || name != tc.wantName {
			t.Errorf("ExtractTableRef(%q) = (%q,%q), want (%q,%q)", tc.query, schema, name, tc.wantSchema, tc.wantName)
		}
	}
	for _, q := range []string{"UPDATE users SET a = 1", "DELETE FROM users", "INSERT INTO users VALUES (1)"} {
		if _, _, err := p.ExtractTableRef(q); err == nil {
			t.Errorf("ExtractTableRef(%q) = nil error, want failure", q)
		}
	}
}

func TestBuildShardedQuery_NullShard(t *testing.T) {
	p := NewSQLParser()
	info := &ShardInfo{Columns: []string{"k"}, IsNumeric: []bool{true}}
	q, err := p.BuildShardedQuery("SELECT * FROM t", info, ShardRange{NullOnly: true})
	if err != nil {
		t.Fatalf("BuildShardedQuery() error = %v", err)
	}
	if !strings.Contains(strings.ToLower(q), "is null") {
		t.Errorf("query = %q, want an IS NULL condition", q)
	}
	if strings.Contains(q, ">=") || strings.Contains(q, "<") {
		t.Errorf("query = %q, want no range comparison for the NULL shard", q)
	}
}

// TestBuildShardedQuery_QualifiedTableName pins the qualifier a shard condition
// uses when the query names its table with a schema. MySQL resolves
// `schema`.`tbl`.`col` and `tbl`.`col`, never "schema.tbl"."col", so the
// condition has to address the bare table (or the explicit alias). Emitting
// `db.tbl`.`id` made every shard query fail with Error 1054 — and, because a
// failed shard used to leave its pipe open, hang the whole parallel export.
func TestBuildShardedQuery_QualifiedTableName(t *testing.T) {
	p := NewSQLParser()
	shard := &ShardInfo{Columns: []string{"id"}}
	rng := ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(4)}, IsLast: true}

	cases := map[string]string{
		"SELECT * FROM imex_ign.qtest":     "id",
		"SELECT * FROM `imex_ign`.`qtest`": "id",
		"SELECT * FROM imex_ign.qtest t":   "t.id",
		"SELECT * FROM qtest":              "id",
	}
	for query, want := range cases {
		out, err := p.BuildShardedQuery(query, shard, rng)
		if err != nil {
			t.Fatalf("BuildShardedQuery(%q): %v", query, err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("BuildShardedQuery(%q) = %q, want it to contain %s", query, out, want)
		}
		if strings.Contains(out, "imex_ign.qtest.") || strings.Contains(out, "`imex_ign.qtest`") {
			t.Errorf("BuildShardedQuery(%q) = %q, dotted name must not become one identifier", query, out)
		}
	}
}

// TestBuildShardedQuery_OrdersByShardKey pins the parallel-export ordering
// contract: every sharded SELECT must sort explicitly on the shard key, so a
// shard's row order does not depend on InnoDB's clustered-index implementation
// detail, and concatenating shards in range order reproduces a single-threaded
// key-ordered scan. The user's own ORDER BY (if any) is replaced — a
// range-concatenated parallel export cannot honour an arbitrary user ordering.
func TestBuildShardedQuery_OrdersByShardKey(t *testing.T) {
	p := NewSQLParser()
	rng := ShardRange{Mins: []interface{}{int64(0)}, Maxs: []interface{}{int64(100)}, IsLast: true}

	cases := []struct {
		name   string
		query  string
		shard  *ShardInfo
		want   []string // fragments that must appear
		forbid []string // fragments that must not (user ORDER BY replaced)
	}{
		{
			name:  "single key, plain table drops redundant qualifier",
			query: "SELECT * FROM t",
			shard: &ShardInfo{Columns: []string{"id"}},
			want:  []string{"order by id asc"},
		},
		{
			name:  "single key, aliased table keeps the alias",
			query: "SELECT * FROM t AS u WHERE u.status = 1",
			shard: &ShardInfo{Columns: []string{"id"}},
			want:  []string{"order by u.id asc"},
		},
		{
			name:  "schema-qualified table drops redundant qualifier",
			query: "SELECT * FROM imex_ign.qtest",
			shard: &ShardInfo{Columns: []string{"id"}},
			want:  []string{"order by id asc"},
		},
		{
			name:  "composite key keeps column order",
			query: "SELECT * FROM t",
			shard: &ShardInfo{Columns: []string{"tenant_id", "user_id"}},
			want:  []string{"order by tenant_id asc, user_id asc"},
		},
		{
			name:   "user ORDER BY is replaced",
			query:  "SELECT * FROM t ORDER BY created_at DESC",
			shard:  &ShardInfo{Columns: []string{"id"}},
			want:   []string{"order by id asc"},
			forbid: []string{"created_at"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := p.BuildShardedQuery(c.query, c.shard, rng)
			if err != nil {
				t.Fatalf("BuildShardedQuery(%q): %v", c.query, err)
			}
			lower := strings.ToLower(out)
			for _, w := range c.want {
				if !strings.Contains(lower, w) {
					t.Errorf("BuildShardedQuery(%q) = %q, want it to contain %q", c.query, out, w)
				}
			}
			for _, f := range c.forbid {
				if strings.Contains(lower, f) {
					t.Errorf("BuildShardedQuery(%q) = %q, must not contain %q (user ORDER BY replaced)", c.query, out, f)
				}
			}
		})
	}
}

// TestHasOrderBy pins the detection that makes a parallel export degrade to a
// single thread when the user asked for an explicit row order: a range-sharded
// export concatenates shards in key order and cannot honour an arbitrary ORDER
// BY, so it must step aside and let the query run verbatim. Only a top-level
// ORDER BY counts — a subquery's ORDER BY does not order the outer result.
func TestHasOrderBy(t *testing.T) {
	p := NewSQLParser()
	cases := []struct {
		name  string
		query string
		want  bool
	}{
		{"no order by", "SELECT * FROM t", false},
		{"where only", "SELECT * FROM t WHERE id > 10", false},
		{"single column", "SELECT * FROM t ORDER BY id", true},
		{"multi column", "SELECT id, name FROM t ORDER BY grp DESC, id ASC", true},
		{"lowercase", "select * from t order by id", true},
		{"qualified column", "SELECT * FROM t ORDER BY t.created_at", true},
		{"expression", "SELECT * FROM t ORDER BY a + b", true},
		{"leading hint then order by", "/*+ parallel(8) */ SELECT * FROM t ORDER BY id", true},
		{"order by in subquery only", "SELECT * FROM (SELECT * FROM u ORDER BY x) AS s", false},
		{"limit without order by", "SELECT * FROM t LIMIT 10", false},
		{"aggregate without order by", "SELECT count(*) FROM t", false},
		{"not a select", "UPDATE t SET x = 1", false},
		{"unparseable", "SELECT FROM", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.HasOrderBy(c.query); got != c.want {
				t.Errorf("HasOrderBy(%q) = %v, want %v", c.query, got, c.want)
			}
		})
	}
}

// TestHasComplexFeatures_AllFallbacks pins the full set of SQL shapes that
// degrade a parallel export to a single thread. Keeping this list explicit
// matters: a shape that slips through is not merely slow — an aggregate or
// window function cut into key ranges produces a silently wrong answer.
func TestHasComplexFeatures_AllFallbacks(t *testing.T) {
	p := NewSQLParser()
	cases := []struct {
		name     string
		query    string
		wantHit  bool
		wantFeat string // substring of the reported feature
	}{
		// 原有顶层子句
		{"group by", "SELECT id FROM t GROUP BY id", true, "GROUP BY"},
		{"having", "SELECT id FROM t HAVING count(*) > 1", true, "HAVING"},
		{"distinct", "SELECT DISTINCT id FROM t", true, "DISTINCT"},
		{"limit", "SELECT * FROM t LIMIT 10", true, "LIMIT"},
		{"explicit join", "SELECT * FROM a JOIN b ON a.id = b.id", true, "JOIN"},
		{"implicit join", "SELECT * FROM a, b", true, "multi-table FROM"},
		{"not a select", "UPDATE t SET x = 1", true, "not a SELECT"},
		{"unparseable", "SELECT FROM", true, "unparseable"},
		// 新增五类
		{"cte", "WITH c AS (SELECT * FROM t) SELECT * FROM c", true, "WITH (CTE)"},
		{"row locking", "SELECT * FROM t FOR UPDATE", true, "row-locking"},
		{"subquery in where", "SELECT * FROM t WHERE id IN (SELECT id FROM u)", true, "subquery"},
		{"scalar subquery", "SELECT (SELECT max(x) FROM u) AS m FROM t", true, "subquery"},
		{"derived table", "SELECT * FROM (SELECT * FROM u) AS s", true, "subquery"},
		{"window function", "SELECT id, ROW_NUMBER() OVER (ORDER BY id) rn FROM t", true, "window function"},
		{"aggregate over window", "SELECT sum(v) OVER (PARTITION BY g) FROM t", true, "window function"},
		{"count star", "SELECT count(*) FROM t", true, "aggregate"},
		{"max", "SELECT max(v) FROM t", true, "aggregate"},
		// 普通单表查询不应降级
		{"plain select", "SELECT * FROM t", false, ""},
		{"where only", "SELECT * FROM t WHERE id > 10", false, ""},
		{"arithmetic expression", "SELECT id, v + 1 AS x FROM t", false, ""},
		{"scalar function", "SELECT id, upper(name) FROM t", false, ""},
		{"order by is separate check", "SELECT * FROM t ORDER BY id", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hit, feat := p.HasComplexFeatures(c.query)
			if hit != c.wantHit {
				t.Fatalf("HasComplexFeatures(%q) = (%v, %q), want hit=%v", c.query, hit, feat, c.wantHit)
			}
			if c.wantHit && !strings.Contains(strings.ToLower(feat), strings.ToLower(c.wantFeat)) {
				t.Errorf("HasComplexFeatures(%q) feature = %q, want it to contain %q", c.query, feat, c.wantFeat)
			}
		})
	}
}

// TestShardQueryColumnQualifier pins the short-SQL contract: injected shard-key
// columns carry a table qualifier only when the query binds them to one. A plain
// single table resolves a bare `id` identically, so repeating a (possibly long)
// table name in every probe's SELECT/WHERE/ORDER BY is pure bloat. An explicit
// alias is the name the user's own WHERE already uses and must be kept.
func TestShardQueryColumnQualifier(t *testing.T) {
	p := NewSQLParser()
	be := backend.Must(backend.EngineMySQL)
	info := &ShardInfo{Columns: []string{"id"}, IsNumeric: []bool{true}}
	rng := ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(9)}, IsLast: true}
	boundary := []interface{}{int64(1)}

	cases := []struct {
		name      string
		query     string
		wantFrag  string // must appear in both the shard SELECT and the probe
		forbidden string // must not appear (the redundant qualifier)
	}{
		{
			name:      "long bare table name is dropped",
			query:     "SELECT * FROM a_very_long_order_detail_table_name",
			wantFrag:  "id",
			forbidden: "a_very_long_order_detail_table_name.id",
		},
		{
			name:      "schema-qualified bare table is dropped",
			query:     "SELECT * FROM warehouse.a_very_long_table_name",
			wantFrag:  "id",
			forbidden: "a_very_long_table_name.id",
		},
		{
			name:      "explicit alias is kept",
			query:     "SELECT * FROM a_very_long_table_name AS x WHERE x.status = 1",
			wantFrag:  "x.id",
			forbidden: "a_very_long_table_name.id",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			shard, err := p.BuildShardedQueryFor(c.query, info, rng, be)
			if err != nil {
				t.Fatalf("BuildShardedQueryFor: %v", err)
			}
			probe, err := p.BuildProbeQuery(c.query, info, boundary, be, 0)
			if err != nil {
				t.Fatalf("BuildProbeQuery: %v", err)
			}
			for label, sql := range map[string]string{"shard": shard, "probe": probe} {
				lower := strings.ToLower(sql)
				if !strings.Contains(lower, strings.ToLower(c.wantFrag)) {
					t.Errorf("%s %s missing %q: %s", c.name, label, c.wantFrag, sql)
				}
				if strings.Contains(lower, strings.ToLower(c.forbidden)) {
					t.Errorf("%s %s still carries redundant qualifier %q: %s", c.name, label, c.forbidden, sql)
				}
			}
		})
	}
}

// TestBuildProbeQueryLimitDialect pins the LIMIT rendering of the keyset probe
// across engines. vitess serialises an offset LIMIT as MySQL's `limit off,
// rowcount`; PostgreSQL and Dameng reject that spelling (SQLSTATE 42601), so
// those engines must get the standard `LIMIT 1 OFFSET off` form instead. MySQL
// keeps the byte-for-byte rendering the export has always produced.
func TestBuildProbeQueryLimitDialect(t *testing.T) {
	p := NewSQLParser()
	info := &ShardInfo{Columns: []string{"id"}, IsNumeric: []bool{true}}
	const query = "SELECT * FROM app.t"

	cases := []struct {
		name    string
		engine  backend.Engine
		wantSQL string
		badSQL  string
	}{
		{"mysql comma form", backend.EngineMySQL, "limit 3, 1", "offset"},
		{"pg standard offset", backend.EnginePG, "limit 1 OFFSET 3", "limit 3,"},
		{"dm standard offset", backend.EngineDM, "limit 1 OFFSET 3", "limit 3,"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			probe, err := p.BuildProbeQuery(query, info, nil, backend.Must(c.engine), 3)
			if err != nil {
				t.Fatalf("BuildProbeQuery: %v", err)
			}
			lower := strings.ToLower(probe)
			if !strings.Contains(lower, strings.ToLower(c.wantSQL)) {
				t.Errorf("probe missing %q: %s", c.wantSQL, probe)
			}
			if strings.Contains(lower, strings.ToLower(c.badSQL)) {
				t.Errorf("probe still carries %q: %s", c.badSQL, probe)
			}
		})
	}
}
