package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
)

// This file implements the "keyset boundary probe" shard planner — the only
// planner on the parallel path. It targets the shape this tool's parallel path
// already restricts the query to: a single table, optionally filtered by a
// WHERE clause (see HasComplexFeatures). It estimates the *filtered* row count
// with EXPLAIN and places every boundary by walking the filtered result set
// with a keyset seek, which keeps shards even when the query has a selective
// WHERE and avoids any table-wide MIN/MAX or statistics scan.
//
// The steps:
//   1. EXPLAIN the (filtered) query to estimate the total row count s.
//   2. step = rows per shard, fixed at --shard-rows (default 1M).
//   3. numRanges = ceil(s / step) — the data volume, not --threads, decides how
//      many ranges exist; --threads only bounds how many are read at once.
//      numRanges is capped at --max-shard-ranges (default 64).
//   4. Walk the result set step rows at a time. Each probe carries BOTH the
//      user's WHERE (preserved) and the previous boundary (`key > last`), so
//      the server seeks to the last boundary on the key index instead of
//      re-reading preceding rows — O(n) rather than O(n^2).
//   5. Boundaries belong to the shard on their LEFT: first (.., v1], middle
//      (v[i-1], v[i]], last (vm, ..). Open ends emit no MIN/MAX bound at all.
//
// Any failure is non-fatal: planShardRangesWithQuery returns nil and the caller
// degrades to single-threaded, so this path can never silently drop rows.

// probePlannerSupported lists the engines whose EXPLAIN output this file knows
// how to read. MySQL (and its MariaDB/OceanBase siblings, all EngineMySQL)
// expose a `rows` column; PostgreSQL returns JSON with a "Plan Rows" field.
// Dameng and SQL Server have no measured EXPLAIN shape, so they cannot supply
// the row estimate this planner needs and fall back to single-threaded export.
func probePlannerSupported(be backend.Backend) bool {
	if be == nil {
		return false
	}
	switch be.Engine() {
	case backend.EngineMySQL, backend.EnginePG:
		return true
	}
	return false
}

// probePlan is the EXPLAIN-derived setup shared by the batch and streaming
// planners: how many ranges to cut and how many rows per step. Computing it in
// one place guarantees both paths plan the same shards. step is the fixed
// target rows per shard (--shard-rows, default 1M) and maxRanges is the hard
// cap (--max-shard-ranges, default 64); --threads is not consulted here — it
// only bounds worker concurrency in exportParallel.
type probePlan struct {
	numRanges int
	step      int64
	total     int64
}

// planProbe computes the probe plan. It returns nil when the run must degrade to
// single-threaded: an unknown engine, a nullable key, no usable EXPLAIN estimate,
// or a result set too small to fill two ranges.
func planProbe(db *sql.DB, be backend.Backend, target shardTarget, info *ShardInfo, query string, parser *SQLParser, step int64, maxRanges int) *probePlan {
	if parser == nil || !probePlannerSupported(be) || len(info.Columns) == 0 {
		return nil
	}
	if maxRanges < 1 {
		maxRanges = maxShardRanges
	}
	// A NULL shard key cannot be reached by a `key > last` keyset seek, so a
	// probe would silently drop those rows. Degrade to single-threaded.
	if anyNullable(info.Nullable) {
		common.Logger.Warn("nullable shard key, using single-threaded export", "table", target.display())
		return nil
	}
	if step < 1 {
		step = 1
	}

	// Step 1: estimate the filtered row count.
	total, ok := explainRowCount(db, be, query)
	if !ok || total <= 0 {
		common.Logger.Debug("keyset probe: no usable EXPLAIN row estimate, using single-threaded export", "table", target.display())
		return nil
	}

	// Steps 2+3: fixed step → range count from the data volume, not threads.
	numRanges := int((total + step - 1) / step)
	if numRanges < 2 {
		common.Logger.Warn("result set below one shard step, using single-threaded export",
			"table", target.display(), "estimated_rows", total, "step", step)
		return nil
	}

	// Cap the range count. A huge total must not become thousands of pipes and
	// probe round-trips. When capped, the step MUST be recomputed from the
	// capped count: truncating the count alone would leave every row beyond
	// cap*originalStep in the final shard, turning a guard into severe skew.
	if numRanges > maxRanges {
		numRanges = maxRanges
		step = (total + int64(numRanges) - 1) / int64(numRanges)
		if step < 1 {
			step = 1
		}
		common.Logger.Info("shard range count capped, effective step recomputed",
			"table", target.display(), "estimated_rows", total,
			"max_ranges", maxRanges, "effective_step", step)
	}
	return &probePlan{numRanges: numRanges, step: step, total: total}
}

func planShardRangesWithQuery(db *sql.DB, be backend.Backend, target shardTarget, info *ShardInfo, query string, parser *SQLParser, step int64, maxRanges int) []ShardRange {
	plan := planProbe(db, be, target, info, query, parser, step, maxRanges)
	if plan == nil {
		return nil
	}

	// Walk the filtered result set with keyset seeks (batch: all boundaries
	// first, then export).
	bounds := probeBoundaries(db, parser, query, be, info, plan.numRanges, plan.step)
	if len(bounds) < 1 {
		common.Logger.Debug("keyset probe: no boundary found, using single-threaded export", "table", target.display())
		return nil
	}

	// Boundaries belong to the shard on their left.
	ranges := rangesFromProbeBounds(info, bounds)
	common.Logger.Info("shard ranges from keyset probe",
		"table", target.display(), "shard_key", info.Columns[0],
		"estimated_rows", plan.total, "step", plan.step, "ranges", len(ranges))
	return ranges
}

// streamProbeRanges is the streaming counterpart of probeBoundaries +
// rangesFromProbeBounds. It walks the filtered result set one boundary at a
// time and calls emit for each finished range THE MOMENT it is determined:
//   - the first boundary v0 closes range 0 as (.., v0];
//   - each later boundary vi closes range i as (v[i-1], vi];
//   - when probing stops (exhausted, capped, or ctx cancelled), the open tail
//     (v_last, ..) is emitted.
//
// The caller starts exporting a range inside emit while this function goes on
// to probe the next boundary — that is the "probe while exporting" pipeline.
// The ranges are produced through the same probeFirstRange / probeMiddleRange /
// probeTailRange builders as the batch path, so for a given boundary sequence
// the two paths emit byte-identical shard SQL.
//
// firstBoundary is the boundary from the caller's synchronous first probe; it
// is passed in so the caller can decide to degrade to single-threaded BEFORE
// allocating pipes or starting the output writer. Returns the number of
// ranges emitted.
func streamProbeRanges(ctx context.Context, db *sql.DB, parser *SQLParser, query string, be backend.Backend, info *ShardInfo, plan *probePlan, firstBoundary []interface{}, emit func(idx int, r ShardRange)) int {
	// Range 0 is already determined by the first boundary.
	emit(0, probeFirstRange(info, firstBoundary))
	n := 1

	last := firstBoundary
	// One boundary per remaining range; the last range is the open tail and
	// needs no probe of its own (same count as batch: numRanges-1 probes total).
	for i := 1; i < plan.numRanges-1; i++ {
		if err := ctx.Err(); err != nil {
			break
		}
		vals, ok := probeOneBoundary(db, parser, query, be, info, last, plan.step)
		if !ok {
			break
		}
		if sameBoundTuple(vals, last) {
			// Non-unique user --shard-key: a keyset seek cannot split a run of
			// identical values. Same skip as the batch planner.
			continue
		}
		emit(n, probeMiddleRange(info, last, vals))
		n++
		last = vals
	}

	// Open tail: (last, ..). Always emitted — the batch path likewise ends
	// with one range after the final boundary.
	emit(n, probeTailRange(info, last))
	n++
	return n
}

// explainRowCount returns the optimizer's estimated number of rows the query
// returns. This is a statistic, not a count, and that is intentional: reading
// it is O(1) and it already accounts for the WHERE clause, which a bare
// information_schema.TABLE_ROWS lookup does not.
func explainRowCount(db *sql.DB, be backend.Backend, query string) (int64, bool) {
	if be != nil && be.Engine() == backend.EnginePG {
		return explainRowCountJSON(db, query)
	}
	// EngineMySQL covers MySQL, MariaDB and OceanBase (all speak the MySQL wire
	// protocol). The tabular EXPLAIN reader is the stable, verified path for
	// MySQL/MariaDB, so try it first — those engines never pay for the fallback.
	// OceanBase answers tabular EXPLAIN with one opaque text column ("Query
	// Plan") that the column reader cannot use; only then fall back to
	// FORMAT=JSON and read the structured estimate out of the plan document.
	if n, ok := explainRowCountColumns(db, query); ok {
		return n, true
	}
	return explainRowCountMySQLJSON(db, query)
}

// explainRowCountColumns reads MySQL's tabular EXPLAIN. For a single-table
// query the driver table is the first row. Its `rows` column is the number of
// rows the optimizer expects to *scan*, NOT the number it expects to return:
// with a selective WHERE, `rows` stays at the table's cardinality while the
// `filtered` column carries the WHERE selectivity percentage. Using `rows`
// alone would overestimate the chunk size by 1/selectivity, so the very first
// keyset probe would seek past the end of the filtered result set and find
// nothing. Multiplying by filtered/100 yields the estimated output rows.
// Column lookup is by name rather than position because MariaDB and OceanBase
// do not all agree on the column order. MySQL/MariaDB expose `rows` (scanned
// rows, to be multiplied by `filtered`); OceanBase MySQL mode exposes
// `EST. ROWS` / `EST.ROWS` (already an estimated output row count, so it must
// NOT be multiplied by a selectivity). normalizeExplainColumn folds the
// spacing/punctuation variants into one token so both dialects are read.
func explainRowCountColumns(db *sql.DB, query string) (int64, bool) {
	sqlText := "EXPLAIN " + query
	common.LogInteractionSQL(sqlText)
	rows, err := db.Query(common.TagSQL(sqlText))
	if err != nil {
		common.Logger.Debug("explain failed for shard estimate", "error", err.Error())
		return 0, false
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return 0, false
	}
	rowsIdx, estRowsIdx, filteredIdx := -1, -1, -1
	for i, name := range cols {
		switch normalizeExplainColumn(name) {
		case "rows":
			rowsIdx = i
		case "estrows":
			estRowsIdx = i
		case "filtered":
			filteredIdx = i
		}
	}
	// OceanBase's EST. ROWS is already the estimated number of returned rows,
	// so prefer it over MySQL's scanned-rows column when both happen to be
	// present and skip the filtered multiplication below.
	estOutput := false
	if estRowsIdx >= 0 {
		rowsIdx = estRowsIdx
		estOutput = true
	} else if rowsIdx < 0 {
		return 0, false
	}

	for rows.Next() {
		cells := make([]interface{}, len(cols))
		dest := make([]interface{}, len(cols))
		for i := range cells {
			dest[i] = &cells[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return 0, false
		}
		scanned, ok := explainRowsValue(cells[rowsIdx])
		if !ok {
			continue
		}
		// filtered is a percentage (e.g. 33.33 => 0.3333). Engines without
		// the column report 100. Clamp to (0,100] so a bad statistic cannot
		// turn the estimate into zero or a negative chunk size.
		filtered := 100.0
		if !estOutput && filteredIdx >= 0 {
			if f, ok := explainFilteredValue(cells[filteredIdx]); ok && f > 0 && f <= 100 {
				filtered = f
			}
		}
		est := int64(float64(scanned) * filtered / 100.0)
		if est < 1 {
			est = 1
		}
		return est, true
	}
	if err := rows.Err(); err != nil {
		return 0, false
	}
	return 0, false
}

// normalizeExplainColumn folds an EXPLAIN column label into a single token so
// dialect spellings of the same statistic compare equal: "EST. ROWS",
// "EST.ROWS", "est_rows" and "Est. Rows" all become "estrows"; "Rows" becomes
// "rows". This keeps column matching case-insensitive and position-independent
// across MySQL, MariaDB and OceanBase.
func normalizeExplainColumn(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '.' || r == '_' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// explainFilteredValue converts the EXPLAIN `filtered` cell into a percentage.
// MySQL returns it as float64/[]byte; other engines may use an integer.
func explainFilteredValue(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case []byte:
		return parseFloat(string(x))
	case string:
		return parseFloat(x)
	case float64:
		return x, x > 0
	case float32:
		return float64(x), x > 0
	case int64:
		return float64(x), x > 0
	case int:
		return float64(x), x > 0
	case uint64:
		return float64(x), x > 0
	default:
		return 0, false
	}
}

func parseFloat(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil && f > 0
}

// explainRowCountJSON reads PostgreSQL's `EXPLAIN (FORMAT JSON)`. The top-level
// array holds one plan; "Plan Rows" is the estimated output row count.
func explainRowCountJSON(db *sql.DB, query string) (int64, bool) {
	sqlText := "EXPLAIN (FORMAT JSON) " + query
	common.LogInteractionSQL(sqlText)
	var raw string
	if err := db.QueryRow(common.TagSQL(sqlText)).Scan(&raw); err != nil {
		common.Logger.Debug("explain (format json) failed for shard estimate", "error", err.Error())
		return 0, false
	}
	var plans []struct {
		Plan struct {
			PlanRows int64 `json:"Plan Rows"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(raw), &plans); err != nil || len(plans) == 0 {
		return 0, false
	}
	n := plans[0].Plan.PlanRows
	return n, n > 0
}

// explainRowCountMySQLJSON is the fallback used when a MySQL-wire engine's
// tabular EXPLAIN yields no usable estimate — OceanBase MySQL mode is the
// reason it exists: its tabular EXPLAIN returns a single opaque `Query Plan`
// text column, so no `rows`/`EST. ROWS` column can be matched. FORMAT=JSON
// returns the same plan as a structured document; for OceanBase (measured on
// CE 4.4.2.1 via go-sql-driver) the wire shape is still one `Query Plan` column,
// but the JSON is emitted as one line per result row, with the root operator's
// estimate under the "EST.ROWS" key (already an output-row count).
//
// This path is deliberately narrow: it only answers the tabular reader's
// failure, parses one known key, and degrades to (0,false) on any ambiguity. A
// stock MySQL/MariaDB never reaches it because the tabular path succeeds first,
// so their EXPLAIN (FORMAT=JSON) schema — which uses a different key set — is
// neither consulted nor broken.
func explainRowCountMySQLJSON(db *sql.DB, query string) (int64, bool) {
	sqlText := "EXPLAIN FORMAT=JSON " + query
	common.LogInteractionSQL(sqlText)
	rows, err := db.Query(common.TagSQL(sqlText))
	if err != nil {
		common.Logger.Debug("explain format=json failed for shard estimate", "error", err.Error())
		return 0, false
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return 0, false
	}

	// OceanBase streams the JSON document as one text cell per row. Join every
	// cell across every row so the parser sees one complete JSON document,
	// regardless of whether the engine returned one row or many.
	var buf strings.Builder
	for rows.Next() {
		cells := make([]interface{}, len(cols))
		dest := make([]interface{}, len(cols))
		for i := range cells {
			dest[i] = &cells[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return 0, false
		}
		for _, c := range cells {
			switch v := c.(type) {
			case []byte:
				buf.Write(v)
				buf.WriteByte('\n')
			case string:
				buf.WriteString(v)
				buf.WriteByte('\n')
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, false
	}

	var plan struct {
		EstRows int64 `json:"EST.ROWS"`
	}
	if err := json.Unmarshal([]byte(buf.String()), &plan); err != nil {
		common.Logger.Debug("explain format=json plan unparseable for shard estimate", "error", err.Error())
		return 0, false
	}
	return plan.EstRows, plan.EstRows > 0
}

// explainRowsValue converts the driver's representation of an EXPLAIN `rows`
// cell into an int64. Text-protocol drivers hand back []byte; typed drivers may
// hand back an integer directly.
func explainRowsValue(v interface{}) (int64, bool) {
	switch x := v.(type) {
	case []byte:
		return parseRowsInt(string(x))
	case string:
		return parseRowsInt(x)
	case int64:
		return x, x > 0
	case int:
		return int64(x), x > 0
	case int32:
		return int64(x), x > 0
	case uint64:
		// go-sql-driver returns MySQL's unsigned EXPLAIN `rows` as uint64.
		// Guard against overflow before narrowing to int64.
		if x > uint64(math.MaxInt64) {
			return 0, false
		}
		return int64(x), x > 0
	case uint:
		if uint64(x) > uint64(math.MaxInt64) {
			return 0, false
		}
		return int64(x), x > 0
	case uint32:
		return int64(x), x > 0
	case float64:
		return int64(x), x > 0
	default:
		return 0, false
	}
}

func parseRowsInt(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n, err == nil && n > 0
}

// probeOneBoundary runs a single keyset seek and returns the boundary tuple,
// normalized exactly as the batch planner expects. last==nil means the first
// probe (no keyset condition, pure ORDER BY + LIMIT); otherwise the seek is
// `key > last`. ok=false means no row came back (result set exhausted) or the
// probe failed; the caller stops collecting boundaries in either case. This is
// the unit both the batch planner and the streaming producer use, so their
// boundaries — and therefore their rendered shard SQL — are identical.
func probeOneBoundary(db *sql.DB, parser *SQLParser, query string, be backend.Backend, info *ShardInfo, last []interface{}, c int64) ([]interface{}, bool) {
	probeSQL, err := parser.BuildProbeQuery(query, info, last, be, c-1)
	if err != nil {
		common.Logger.Warn("keyset probe: failed to build probe query", "reason", err.Error())
		return nil, false
	}
	common.LogInteractionSQL(probeSQL)

	rows, err := db.Query(common.TagSQL(probeSQL))
	if err != nil {
		common.Logger.Warn("keyset probe failed, stopping boundary collection", "reason", err.Error())
		return nil, false
	}

	vals := make([]interface{}, len(info.Columns))
	dest := make([]interface{}, len(info.Columns))
	for j := range vals {
		dest[j] = &vals[j]
	}
	fetched := false
	if rows.Next() {
		if err := rows.Scan(dest...); err == nil {
			fetched = true
		}
	}
	rows.Close()
	if !fetched {
		return nil, false
	}

	for j := range vals {
		vals[j] = exactValue(vals[j], info.IsNumeric[j])
	}
	return vals, true
}

// probeBoundaries walks the filtered result set c rows at a time. The first
// probe carries no keyset condition — ORDER BY key ASC + LIMIT already returns
// the c-th filtered row from the smallest key. Later probes use `key > last`
// (strict) so the boundary row belongs only to the shard on its left. Each
// boundary is a full key tuple so composite keys are supported. No MIN sentinel
// is planted: the returned slice holds only boundaries actually found, so an
// empty slice means the filtered result set was too small to split.
func probeBoundaries(db *sql.DB, parser *SQLParser, query string, be backend.Backend, info *ShardInfo, numRanges int, c int64) [][]interface{} {
	bounds := make([][]interface{}, 0, numRanges-1)
	var last []interface{}

	for i := 0; i < numRanges-1; i++ {
		vals, ok := probeOneBoundary(db, parser, query, be, info, last, c)
		if !ok {
			// The filtered result set has fewer rows than estimated, or a probe
			// failed; everything from `last` on belongs to the final shard.
			break
		}
		if len(last) > 0 && sameBoundTuple(vals, last) {
			// Unique keys cannot produce this, but a user-chosen --shard-key can:
			// a run of identical values cannot be split by a keyset seek.
			continue
		}
		bounds = append(bounds, vals)
		last = vals
	}
	return bounds
}

// exactBound normalizes a MIN/MAX tuple exactly as probe results are
// normalized, so the open-end sentinels and probed boundaries take the same
// form when the query builder renders them.
func exactBound(src []interface{}, info *ShardInfo) []interface{} {
	out := make([]interface{}, len(src))
	for i, v := range src {
		out[i] = exactValue(v, info.IsNumeric[i])
	}
	return out
}

func sameBoundTuple(a, b []interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if fmt.Sprintf("%v", a[i]) != fmt.Sprintf("%v", b[i]) {
			return false
		}
	}
	return true
}

// The three range builders below are the single source of truth for boundary
// ownership, shared by the batch planner (rangesFromProbeBounds) and the
// streaming planner (exportParallel's producer). Keeping them in one place is
// what makes "probe while exporting" produce byte-identical output to "probe
// everything, then export": both construct each range from the same helper.
// Boundaries belong to the shard on their LEFT: a value v[i] is admitted by
// (.., v[i]] and excluded by (v[i], ..), so a unique key lands in one range.
func probeFirstRange(info *ShardInfo, v []interface{}) ShardRange {
	return ShardRange{NoLower: true, Maxs: exactBound(v, info), UpperInclusive: true}
}

func probeMiddleRange(info *ShardInfo, lo, v []interface{}) ShardRange {
	return ShardRange{Mins: exactBound(lo, info), Maxs: exactBound(v, info), LowerExclusive: true, UpperInclusive: true}
}

func probeTailRange(info *ShardInfo, v []interface{}) ShardRange {
	return ShardRange{Mins: exactBound(v, info), LowerExclusive: true, NoUpper: true, IsLast: true}
}

// rangesFromProbeBounds turns the ascending probed boundaries v[0..n-1] into
// n+1 left-owned ranges: first (.., v0], middle (v[i-1], v[i]], last (vn-1, ..).
// The first and last ranges use open ends (NoLower / NoUpper): no MIN/MAX scan
// is needed because an open end simply omits its bound. With a unique shard key
// each filtered row lands in exactly one range: a boundary value v[i] is
// admitted by the range on its left (<= v[i]) and excluded by the one on its
// right (> v[i]).
func rangesFromProbeBounds(info *ShardInfo, bounds [][]interface{}) []ShardRange {
	n := len(bounds)
	ranges := make([]ShardRange, 0, n+1)
	for i := 0; i <= n; i++ {
		switch {
		case i == 0:
			ranges = append(ranges, probeFirstRange(info, bounds[0]))
		case i == n:
			ranges = append(ranges, probeTailRange(info, bounds[n-1]))
		default:
			ranges = append(ranges, probeMiddleRange(info, bounds[i-1], bounds[i]))
		}
	}
	return ranges
}
