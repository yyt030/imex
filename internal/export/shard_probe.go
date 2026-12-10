package export

import (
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
//   2. step = rows per shard, fixed at --min-parallel-rows (default 1M).
//   3. numRanges = ceil(s / step) — the data volume, not --threads, decides how
//      many ranges exist; --threads only bounds how many are read at once.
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

// planShardRangesWithQuery is the sole range planner on the parallel path. It
// returns nil when the run must degrade to single-threaded: an unknown engine,
// no usable EXPLAIN estimate, a nullable key, or a result set too small to fill
// even two ranges. The parser is the run's own, so probe SQL uses the same AST
// grammar as the shard export. step is the fixed target rows per shard
// (--min-parallel-rows, default 1M); --threads is not consulted here — it only
// bounds worker concurrency in exportParallel.
func planShardRangesWithQuery(db *sql.DB, be backend.Backend, target shardTarget, info *ShardInfo, query string, parser *SQLParser, step int64) []ShardRange {
	if parser == nil || !probePlannerSupported(be) || len(info.Columns) == 0 {
		return nil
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
	if numRanges > maxShardRanges {
		numRanges = maxShardRanges
		step = (total + int64(numRanges) - 1) / int64(numRanges)
		if step < 1 {
			step = 1
		}
		common.Logger.Info("shard range count capped, effective step recomputed",
			"table", target.display(), "estimated_rows", total,
			"max_ranges", maxShardRanges, "effective_step", step)
	}

	// Step 4: walk the filtered result set with keyset seeks.
	bounds := probeBoundaries(db, parser, query, be, info, numRanges, step)
	if len(bounds) < 1 {
		common.Logger.Debug("keyset probe: no boundary found, using single-threaded export", "table", target.display())
		return nil
	}

	// Step 5: boundaries belong to the shard on their left.
	ranges := rangesFromProbeBounds(info, bounds)
	common.Logger.Info("shard ranges from keyset probe",
		"table", target.display(), "shard_key", info.Columns[0],
		"estimated_rows", total, "step", step, "ranges", len(ranges))
	return ranges
}

// explainRowCount returns the optimizer's estimated number of rows the query
// returns. This is a statistic, not a count, and that is intentional: reading
// it is O(1) and it already accounts for the WHERE clause, which a bare
// information_schema.TABLE_ROWS lookup does not.
func explainRowCount(db *sql.DB, be backend.Backend, query string) (int64, bool) {
	if be != nil && be.Engine() == backend.EnginePG {
		return explainRowCountJSON(db, query)
	}
	return explainRowCountColumns(db, query)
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
		probeSQL, err := parser.BuildProbeQuery(query, info, last, be, c-1)
		if err != nil {
			common.Logger.Warn("keyset probe: failed to build probe query", "reason", err.Error())
			break
		}
		common.LogInteractionSQL(probeSQL)

		rows, err := db.Query(common.TagSQL(probeSQL))
		if err != nil {
			common.Logger.Warn("keyset probe failed, using boundaries collected so far",
				"boundary", i, "reason", err.Error())
			break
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
			// The filtered result set has fewer rows than estimated; everything
			// from `last` on belongs to the final shard.
			break
		}

		for j := range vals {
			vals[j] = exactValue(vals[j], info.IsNumeric[j])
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
		r := ShardRange{
			IsLast:         i == n,
			LowerExclusive: i > 0,
			UpperInclusive: i < n,
		}
		switch {
		case i == 0:
			// First shard: (.., v0]. No lower bound; upper is v0, closed.
			r.NoLower = true
			r.Maxs = exactBound(bounds[0], info)
		case i == n:
			// Last shard: (vn-1, ..). Lower open at vn-1; no upper bound.
			r.NoUpper = true
			r.Mins = exactBound(bounds[n-1], info)
		default:
			// Middle: (v[i-1], v[i]].
			r.Mins = exactBound(bounds[i-1], info)
			r.Maxs = exactBound(bounds[i], info)
		}
		ranges = append(ranges, r)
	}
	return ranges
}
