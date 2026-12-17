package export

import (
	"fmt"
	"strings"

	"github.com/pkg/errors"
	"vitess.io/vitess/go/vt/sqlparser"

	"github.com/imex/internal/backend"
)

// splitLeadingOptimizerHint extracts a leading optimizer hint block
// (e.g. OceanBase/Oracle style "/*+ parallel(8) */" placed before the SELECT
// keyword). vitess parses such statements but silently drops this leading hint
// when re-serializing, so callers must preserve it separately. The returned
// `hint` is "" when the query does not start with an optimizer hint; `rest` is
// the query with the hint removed.
func splitLeadingOptimizerHint(query string) (hint, rest string) {
	trimmed := strings.TrimLeft(query, " \t\n\r")
	offset := len(query) - len(trimmed)
	if strings.HasPrefix(trimmed, "/*+") {
		if end := strings.Index(trimmed, "*/"); end != -1 {
			hintEnd := offset + end + 2
			return query[offset:hintEnd], query[hintEnd:]
		}
	}
	return "", query
}

// SQLParser handles parsing and modification of SQL queries for sharding
type SQLParser struct {
	parser *sqlparser.Parser
}

// NewSQLParser creates a new SQL parser instance
func NewSQLParser() *SQLParser {
	parser, err := sqlparser.New(sqlparser.Options{
		MySQLServerVersion: "8.0.30",
	})
	if err != nil {
		panic(fmt.Sprintf("failed to create SQL parser: %v", err))
	}
	return &SQLParser{
		parser: parser,
	}
}

// BuildShardedQuery takes an original query and injects shard conditions intelligently
func (p *SQLParser) BuildShardedQuery(originalQuery string, shardInfo *ShardInfo, shardRange ShardRange) (string, error) {
	leadingHint, body, err := p.shardedQueryParts(originalQuery, shardInfo, shardRange, true)
	if err != nil {
		return "", err
	}
	return leadingHint + body, nil
}

// BuildShardedQueryFor is BuildShardedQuery for an engine that does not speak
// MySQL: the injected condition and the re-serialized query are rendered in the
// target's own quoting grammar (see shard_render.go), and a composite key is
// bounded the way that engine reads an order. The MySQL family takes the
// identical path it always took, so the byte-for-byte MySQL behaviour lives in
// the case above.
func (p *SQLParser) BuildShardedQueryFor(originalQuery string, shardInfo *ShardInfo, shardRange ShardRange, be backend.Backend) (string, error) {
	reserved, quoteIdent := shardIdentQuoter(be)
	leadingHint, body, err := p.shardedQueryParts(originalQuery, shardInfo, shardRange, shardRowValueComparison(be))
	if err != nil {
		return "", err
	}
	body, err = translateShardQuery(body, reserved, quoteIdent)
	if err != nil {
		return "", err
	}
	return leadingHint + body, nil
}

// shardedQueryParts returns the statement with the shard condition injected,
// split from any leading optimizer hint so a caller that re-renders the body for
// another grammar leaves the hint alone.
func (p *SQLParser) shardedQueryParts(originalQuery string, shardInfo *ShardInfo, shardRange ShardRange, rowValue bool) (hint, body string, err error) {
	// Preserve a leading optimizer hint (OceanBase/Oracle style "/*+ ... */"
	// placed before the SELECT keyword); vitess drops it on re-serialize.
	leadingHint, parseable := splitLeadingOptimizerHint(originalQuery)

	stmt, err := p.parser.Parse(parseable)
	if err != nil {
		return "", "", errors.Wrap(err, "failed to parse SQL")
	}

	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return "", "", errors.New("only SELECT statements are supported for sharding")
	}

	shardCondition := p.buildShardCondition(shardInfo, shardRange, rowValue)
	p.injectShardCondition(selectStmt, shardInfo, shardCondition)

	// A parallel export concatenates the shards in range order, so each shard
	// must return its rows in the same (shard-key) order for the whole stream to
	// match a single-threaded scan. Without an explicit ORDER BY the server is
	// free to return rows in any order — InnoDB's clustered index happens to
	// yield key order today, but that is an implementation detail, not a
	// contract (a covering secondary index or a different engine can break it).
	// Set an ascending ORDER BY on the shard key: it is an indexed
	// primary/unique/explicit key, so the sort is index-backed and adds no
	// filesort. A query carrying a user ORDER BY never reaches this method —
	// exportParallel degrades those to exportSingle via HasOrderBy — so this
	// only adds the key order; the bytes written must stay identical to a
	// single-threaded key-ordered scan.
	p.orderByShardKey(selectStmt, shardInfo)

	body = sqlparser.String(selectStmt)
	if leadingHint != "" {
		hint = leadingHint + " "
	}
	return hint, body, nil
}

// buildShardCondition creates the WHERE condition for sharding
func (p *SQLParser) buildShardCondition(shardInfo *ShardInfo, shardRange ShardRange, rowValue bool) sqlparser.Expr {
	if shardRange.NullOnly {
		// Rows the numeric range shards can never match: the key is NULL.
		return &sqlparser.IsExpr{
			Left:  sqlparser.NewColName(shardInfo.Columns[0]),
			Right: sqlparser.IsNullOp,
		}
	}

	// Open ends of the keyset planner: the first shard has no lower bound and
	// the last has no upper bound. Emit only the bound that exists instead of a
	// redundant `key >= MIN` / `key <= MAX`, which removes the need to scan the
	// table for MIN/MAX at all.
	if shardRange.NoLower || shardRange.NoUpper {
		return p.openEndCondition(shardInfo, shardRange, rowValue)
	}

	lowerOp := sqlparser.GreaterEqualOp
	if shardRange.LowerExclusive {
		lowerOp = sqlparser.GreaterThanOp
	}

	if len(shardInfo.Columns) == 1 {
		colName := shardInfo.Columns[0]
		minVal := shardRange.Mins[0]
		maxVal := shardRange.Maxs[0]

		gteExpr := &sqlparser.ComparisonExpr{
			Operator: lowerOp,
			Left:     sqlparser.NewColName(colName),
			Right:    p.valueToExpr(minVal),
		}

		op := sqlparser.LessThanOp
		if shardRange.IsLast || shardRange.UpperInclusive {
			op = sqlparser.LessEqualOp
		}
		ltExpr := &sqlparser.ComparisonExpr{
			Operator: op,
			Left:     sqlparser.NewColName(colName),
			Right:    p.valueToExpr(maxVal),
		}

		return &sqlparser.AndExpr{
			Left:  gteExpr,
			Right: ltExpr,
		}
	}

	upperOp := sqlparser.LessThanOp
	if shardRange.IsLast || shardRange.UpperInclusive {
		upperOp = sqlparser.LessEqualOp
	}

	// Composite key: use tuple comparison
	// (col1, col2, ...) >= (val1, val2, ...)
	if rowValue {
		cols := make(sqlparser.ValTuple, len(shardInfo.Columns))
		for i, col := range shardInfo.Columns {
			cols[i] = sqlparser.NewColName(col)
		}

		minVals := make(sqlparser.ValTuple, len(shardRange.Mins))
		for i, val := range shardRange.Mins {
			minVals[i] = p.valueToExpr(val)
		}

		gteExpr := &sqlparser.ComparisonExpr{
			Operator: lowerOp,
			Left:     cols,
			Right:    minVals,
		}

		maxVals := make(sqlparser.ValTuple, len(shardRange.Maxs))
		for i, val := range shardRange.Maxs {
			maxVals[i] = p.valueToExpr(val)
		}

		ltExpr := &sqlparser.ComparisonExpr{
			Operator: upperOp,
			Left:     cols,
			Right:    maxVals,
		}

		return &sqlparser.AndExpr{
			Left:  gteExpr,
			Right: ltExpr,
		}
	}

	// An engine without row-value comparisons reads the same order as a chain of
	// per-column tests: (a, b) >= (1, 2) means "a past 1, or a exactly 1 and b
	// from 2 up". Both bounds expand, and the two expansions are ANDed, so the
	// ranges stay a contiguous cover of the key space — which is what makes the
	// merged dump the same set of rows a single-threaded one writes.
	return &sqlparser.AndExpr{
		Left:  p.lexicographicComparison(shardInfo.Columns, shardRange.Mins, lowerOp),
		Right: p.lexicographicComparison(shardInfo.Columns, shardRange.Maxs, upperOp),
	}
}

// openEndCondition builds the WHERE for a keyset range with one open end.
// NoLower → only `key <= upper` (first shard, upper is v0); NoUpper → only
// `key > lower` (last shard, lower is vn-1). Composite keys use the same
// row-value / lexicographic grammar as the two-sided case, with a single bound.
func (p *SQLParser) openEndCondition(shardInfo *ShardInfo, shardRange ShardRange, rowValue bool) sqlparser.Expr {
	noLower := shardRange.NoLower
	var vals []interface{}
	if noLower {
		vals = shardRange.Maxs
	} else {
		vals = shardRange.Mins
	}

	colExprs := make([]sqlparser.Expr, len(shardInfo.Columns))
	for i, c := range shardInfo.Columns {
		colExprs[i] = sqlparser.NewColName(c)
	}
	if len(colExprs) == 1 {
		op := sqlparser.GreaterThanOp
		if noLower {
			op = sqlparser.LessEqualOp // first shard includes its upper boundary
		}
		return &sqlparser.ComparisonExpr{
			Operator: op,
			Left:     colExprs[0],
			Right:    p.valueToExpr(vals[0]),
		}
	}

	op := sqlparser.GreaterThanOp
	if noLower {
		op = sqlparser.LessEqualOp
	}
	if rowValue {
		cols := make(sqlparser.ValTuple, len(colExprs))
		copy(cols, colExprs)
		boundVals := make(sqlparser.ValTuple, len(vals))
		for i, v := range vals {
			boundVals[i] = p.valueToExpr(v)
		}
		return &sqlparser.ComparisonExpr{Operator: op, Left: cols, Right: boundVals}
	}
	return p.lexicographicComparisonExprs(colExprs, vals, op)
}

// lexicographicComparison expands "tuple op (val1, val2, ...)" into OR-of-ANDs
// over the key columns: one disjunct per column, the columns before it compared
// equal, this column carrying the comparison. Only the last disjunct may use the
// inclusive operator — every earlier one has already conceded equality to the
// next column, so it has to be strict or the ranges would overlap: with
// (a, b) >= (15, 1) written as "a >= 15 OR (a = 15 AND b >= 1)", the row
// (15, 0) lands in this shard *and* in the one below it. "a > 15 OR (a = 15 AND
// b >= 1)" puts it where it belongs, and the all-equal tuple is still covered,
// because it satisfies the last disjunct.
func (p *SQLParser) lexicographicComparison(columns []string, vals []interface{}, op sqlparser.ComparisonExprOperator) sqlparser.Expr {
	exprs := make([]sqlparser.Expr, len(columns))
	for i, col := range columns {
		exprs[i] = sqlparser.NewColName(col)
	}
	return p.lexicographicComparisonExprs(exprs, vals, op)
}

// lexicographicComparisonExprs is lexicographicComparison over arbitrary column
// expressions (used by the probe planner, whose columns carry the query's table
// qualifier). The expansion rule is identical: one OR-of-ANDs disjunct per
// column, only the last of which may use the inclusive operator, so adjacent
// ranges never overlap.
func (p *SQLParser) lexicographicComparisonExprs(cols []sqlparser.Expr, vals []interface{}, op sqlparser.ComparisonExprOperator) sqlparser.Expr {
	strict := op
	switch op {
	case sqlparser.GreaterEqualOp:
		strict = sqlparser.GreaterThanOp
	case sqlparser.LessEqualOp:
		strict = sqlparser.LessThanOp
	}

	var disjuncts []sqlparser.Expr
	for i := range cols {
		cmpOp := strict
		if i == len(cols)-1 {
			cmpOp = op
		}
		var term sqlparser.Expr
		for j := 0; j < i; j++ {
			eq := &sqlparser.ComparisonExpr{
				Operator: sqlparser.EqualOp,
				Left:     cols[j],
				Right:    p.valueToExpr(vals[j]),
			}
			if term == nil {
				term = eq
			} else {
				term = &sqlparser.AndExpr{Left: term, Right: eq}
			}
		}
		cmp := &sqlparser.ComparisonExpr{
			Operator: cmpOp,
			Left:     cols[i],
			Right:    p.valueToExpr(vals[i]),
		}
		if term == nil {
			disjuncts = append(disjuncts, cmp)
			continue
		}
		disjuncts = append(disjuncts, &sqlparser.AndExpr{Left: term, Right: cmp})
	}

	var acc sqlparser.Expr
	for _, d := range disjuncts {
		if acc == nil {
			acc = d
			continue
		}
		acc = &sqlparser.OrExpr{Left: acc, Right: d}
	}
	return acc
}

// injectShardCondition injects the shard condition into the SELECT statement
func (p *SQLParser) injectShardCondition(stmt *sqlparser.Select, shardInfo *ShardInfo, condition sqlparser.Expr) {
	if len(stmt.From) == 0 {
		return
	}

	shardTableAlias := p.columnQualifier(stmt.From)

	if shardTableAlias != "" {
		condition = p.qualifyCondition(condition, shardTableAlias)
	}

	if stmt.Where == nil {
		stmt.Where = &sqlparser.Where{
			Type: sqlparser.WhereClause,
			Expr: condition,
		}
	} else {
		stmt.Where.Expr = &sqlparser.AndExpr{
			Left:  stmt.Where.Expr,
			Right: condition,
		}
	}
}

// orderByShardKey sets an ascending ORDER BY on the shard key columns, using
// the same table qualifier injectShardCondition used for the WHERE condition.
// This makes each shard's row order deterministic and identical to a
// single-threaded key-ordered scan, so concatenating shards in range order
// reproduces that scan byte for byte. The shard key is indexed (primary key,
// unique key, or explicit --shard-key), so the ORDER BY is served by the index
// and does not introduce a filesort.
//
// The assignment is unconditional, but a user ORDER BY never reaches this
// method: exportParallel degrades queries with a top-level ORDER BY to
// exportSingle (HasOrderBy), and other ORDER BY shapes are refused by
// HasComplexFeatures. So in the parallel path the assignment adds the key
// order rather than overriding a user's requested order.
func (p *SQLParser) orderByShardKey(stmt *sqlparser.Select, shardInfo *ShardInfo) {
	if len(stmt.From) == 0 || len(shardInfo.Columns) == 0 {
		return
	}
	alias := p.columnQualifier(stmt.From)
	orderBy := make(sqlparser.OrderBy, 0, len(shardInfo.Columns))
	for _, col := range shardInfo.Columns {
		var colExpr *sqlparser.ColName
		if alias != "" {
			colExpr = sqlparser.NewColNameWithQualifier(col, sqlparser.TableName{Name: sqlparser.NewIdentifierCS(alias)})
		} else {
			colExpr = sqlparser.NewColName(col)
		}
		orderBy = append(orderBy, &sqlparser.Order{Expr: colExpr, Direction: sqlparser.AscOrder})
	}
	stmt.OrderBy = orderBy
}

// shardAliasName is the identifier a shard condition has to use to address this
// FROM item. MySQL resolves `schema`.`tbl`.`col` and `tbl`.`col`, never
// "schema.tbl"."col": an unaliased schema-qualified table ("FROM db.tbl") is
// addressable by its bare name, because the implicit alias of a FROM item is its
// table name, not the whole dotted string. Using sqlparser.String(Expr) here is
// what emitted “ where `db.tbl`.id >= 1 “ — Error 1054 on the server.
func shardAliasName(t *sqlparser.AliasedTableExpr) string {
	if !t.As.IsEmpty() {
		return t.As.String()
	}
	if tn, ok := t.Expr.(sqlparser.TableName); ok {
		return tn.Name.String()
	}
	return sqlparser.String(t.Expr)
}

// buildTableAliasMap builds a map of table aliases to table names
func (p *SQLParser) buildTableAliasMap(from []sqlparser.TableExpr) map[string]string {
	aliases := make(map[string]string)

	for _, tableExpr := range from {
		switch t := tableExpr.(type) {
		case *sqlparser.AliasedTableExpr:
			aliases[shardAliasName(t)] = sqlparser.String(t.Expr)
		case *sqlparser.JoinTableExpr:
			p.processJoinTableExpr(t, aliases)
		}
	}

	return aliases
}

// processJoinTableExpr recursively processes JOIN expressions
func (p *SQLParser) processJoinTableExpr(join *sqlparser.JoinTableExpr, aliases map[string]string) {
	if left, ok := join.LeftExpr.(*sqlparser.AliasedTableExpr); ok {
		aliases[shardAliasName(left)] = sqlparser.String(left.Expr)
	} else if leftJoin, ok := join.LeftExpr.(*sqlparser.JoinTableExpr); ok {
		p.processJoinTableExpr(leftJoin, aliases)
	}

	if right, ok := join.RightExpr.(*sqlparser.AliasedTableExpr); ok {
		aliases[shardAliasName(right)] = sqlparser.String(right.Expr)
	} else if rightJoin, ok := join.RightExpr.(*sqlparser.JoinTableExpr); ok {
		p.processJoinTableExpr(rightJoin, aliases)
	}
}

// findShardKeyTable finds which table contains the shard key columns
func (p *SQLParser) findShardKeyTable(columns []string, tableAliases map[string]string) string {
	for alias := range tableAliases {
		return alias
	}
	return ""
}

// columnQualifier decides whether injected shard-key columns carry a table
// qualifier. A single-table query with no explicit alias binds a bare `id` to
// the same column as `users.id`, so the qualifier is dropped: the keyset probe
// repeats it in SELECT, WHERE and ORDER BY on every boundary, and a long table
// name there only bloats the logged and sent SQL. An explicit alias (FROM t AS
// u) is kept because the user's own WHERE may already speak in that name, and
// a multi-table FROM keeps its first qualifier so the injected column stays
// unambiguous. Table names are still parsed exactly as before — only the
// rendering of the injected fragments changes, never the query's result set.
func (p *SQLParser) columnQualifier(from []sqlparser.TableExpr) string {
	aliases := p.buildTableAliasMap(from)
	if len(aliases) == 1 {
		if t, ok := from[0].(*sqlparser.AliasedTableExpr); ok && t.As.IsEmpty() {
			return ""
		}
	}
	return p.findShardKeyTable(nil, aliases)
}

// qualifyCondition adds table qualifier to column references in the condition
func (p *SQLParser) qualifyCondition(expr sqlparser.Expr, tableAlias string) sqlparser.Expr {
	switch e := expr.(type) {
	case *sqlparser.ComparisonExpr:
		if col, ok := e.Left.(*sqlparser.ColName); ok {
			if col.Qualifier.IsEmpty() {
				col.Qualifier = sqlparser.NewTableName(tableAlias)
			}
		}
		if tuple, ok := e.Left.(sqlparser.ValTuple); ok {
			for i, expr := range tuple {
				if col, ok := expr.(*sqlparser.ColName); ok {
					if col.Qualifier.IsEmpty() {
						col.Qualifier = sqlparser.NewTableName(tableAlias)
					}
					tuple[i] = col
				}
			}
		}
	case *sqlparser.AndExpr:
		e.Left = p.qualifyCondition(e.Left, tableAlias)
		e.Right = p.qualifyCondition(e.Right, tableAlias)
	case *sqlparser.OrExpr:
		// The lexicographic expansion of a composite key for an engine without
		// row-value comparisons is an OR of ANDs, and every leg needs the same
		// table qualifier the tuple form would have carried.
		e.Left = p.qualifyCondition(e.Left, tableAlias)
		e.Right = p.qualifyCondition(e.Right, tableAlias)
	}
	return expr
}

// valueToExpr converts a Go value to a SQL expression
func (p *SQLParser) valueToExpr(val interface{}) sqlparser.Expr {
	switch v := val.(type) {
	case int:
		return sqlparser.NewIntLiteral(fmt.Sprintf("%d", v))
	case int64:
		return sqlparser.NewIntLiteral(fmt.Sprintf("%d", v))
	case float64:
		return sqlparser.NewFloatLiteral(fmt.Sprintf("%f", v))
	case shardBoundary:
		// Exact text boundary: integers stay integers so the optimizer can use
		// the index range; decimals become an unquoted numeric literal.
		s := string(v)
		if strings.Contains(s, ".") {
			return sqlparser.NewFloatLiteral(s)
		}
		return sqlparser.NewIntLiteral(s)
	case string:
		return sqlparser.NewStrLiteral(v)
	case []byte:
		return sqlparser.NewStrLiteral(string(v))
	default:
		return sqlparser.NewStrLiteral(fmt.Sprintf("%v", v))
	}
}

// BuildProbeQuery builds the keyset pagination probe used by the boundary
// planner. It starts from the user's own query so the WHERE clause, table alias
// and schema qualifier are preserved verbatim, then:
//
//   - replaces the select list with the shard key columns (just the values the
//     probe needs to scan);
//   - ANDs a `key > boundary` keyset condition into the WHERE (or `key >=`
//     for the first probe, whose boundary is the global MIN);
//   - orders by the shard key so OFFSET counts in key order;
//   - sets LIMIT 1 OFFSET off, so only the row that becomes the next boundary
//     is transferred.
//
// The keyset condition lets the server seek to `boundary` on the key index
// instead of re-reading every row before it — the difference between linear
// and quadratic probe cost as the shard index grows. The result is rendered in
// the target engine's grammar via the same translateShardQuery path the shard
// export uses.
// BuildProbeQuery builds a keyset boundary probe. An empty boundary means the
// first probe: it keeps the user's WHERE, adds ORDER BY <shard key> ASC and the
// LIMIT/OFFSET only — no `key >= MIN` guard, because ORDER BY already walks from
// the smallest filtered row. A non-empty boundary adds `key > boundary` so the
// next probe seeks past the previous boundary on the key index.
func (p *SQLParser) BuildProbeQuery(originalQuery string, shardInfo *ShardInfo, boundary []interface{}, be backend.Backend, off int64) (string, error) {
	_, parseable := splitLeadingOptimizerHint(originalQuery)
	stmt, err := p.parser.Parse(parseable)
	if err != nil {
		return "", errors.Wrap(err, "failed to parse SQL for probe")
	}
	sel, ok := stmt.(*sqlparser.Select)
	if !ok {
		return "", errors.New("probe query is not a SELECT")
	}

	// Qualify the shard columns with the table alias the user's query used, if
	// any: `FROM t AS u WHERE u.status=1` must probe `u.id`, not bare `id`.
	alias := p.columnQualifier(sel.From)
	keyExprs := make([]sqlparser.Expr, len(shardInfo.Columns))
	for i, col := range shardInfo.Columns {
		var colExpr *sqlparser.ColName
		if alias != "" {
			colExpr = sqlparser.NewColNameWithQualifier(col, sqlparser.TableName{Name: sqlparser.NewIdentifierCS(alias)})
		} else {
			colExpr = sqlparser.NewColName(col)
		}
		keyExprs[i] = colExpr
	}

	// Replace the select list with just the shard key columns.
	selectExprs := make([]sqlparser.SelectExpr, 0, len(keyExprs))
	for _, e := range keyExprs {
		selectExprs = append(selectExprs, &sqlparser.AliasedExpr{Expr: e})
	}
	sel.SetSelectExprs(selectExprs...)

	// No keyset condition on the first probe: ORDER BY key ASC + LIMIT already
	// returns the c-th filtered row from the smallest key. A boundary is added
	// only for later probes, as `key > boundary` (strict), so the boundary row
	// belongs solely to the shard on its left.
	if len(boundary) > 0 {
		var keyCond sqlparser.Expr
		if len(keyExprs) == 1 {
			keyCond = &sqlparser.ComparisonExpr{
				Operator: sqlparser.GreaterThanOp,
				Left:     keyExprs[0],
				Right:    p.valueToExpr(boundary[0]),
			}
		} else if shardRowValueComparison(be) {
			left := make(sqlparser.ValTuple, len(keyExprs))
			right := make(sqlparser.ValTuple, len(boundary))
			copy(left, keyExprs)
			for i, v := range boundary {
				right[i] = p.valueToExpr(v)
			}
			keyCond = &sqlparser.ComparisonExpr{Operator: sqlparser.GreaterThanOp, Left: left, Right: right}
		} else {
			keyCond = p.lexicographicComparisonExprs(keyExprs, boundary, sqlparser.GreaterThanOp)
		}

		// AND the keyset condition into the user's WHERE (which is preserved).
		if sel.Where == nil {
			sel.Where = &sqlparser.Where{Type: sqlparser.WhereClause, Expr: keyCond}
		} else {
			sel.Where.Expr = &sqlparser.AndExpr{Left: sel.Where.Expr, Right: keyCond}
		}
	}

	// ORDER BY the shard key so OFFSET counts in key order and the probe returns
	// the boundary row deterministically. A user ORDER BY never reaches this
	// probe (exportParallel degrades such queries), so this sets the key order
	// for the probe rather than overriding a user's ordering.
	orderBy := make(sqlparser.OrderBy, 0, len(keyExprs))
	for _, e := range keyExprs {
		orderBy = append(orderBy, &sqlparser.Order{Expr: e, Direction: sqlparser.AscOrder})
	}
	sel.OrderBy = orderBy

	// LIMIT 1 OFFSET off. vitess serialises a Limit that carries an Offset as
	// MySQL's `limit off, rowcount`, which PostgreSQL, Gauss and Dameng reject
	// (SQLSTATE 42601). For those engines serialize only `limit 1` and append the
	// standard `OFFSET off` clause ourselves, after the identifier/literal
	// translation. MySQL takes the unchanged byte-for-byte path.
	reserved, quoteIdent := shardIdentQuoter(be)
	if reserved == nil {
		sel.Limit = &sqlparser.Limit{
			Rowcount: sqlparser.NewIntLiteral("1"),
			Offset:   sqlparser.NewIntLiteral(fmt.Sprintf("%d", off)),
		}
	} else {
		sel.Limit = &sqlparser.Limit{Rowcount: sqlparser.NewIntLiteral("1")}
	}

	body := sqlparser.String(sel)
	if reserved != nil {
		translated, err := translateShardQuery(body, reserved, quoteIdent)
		if err != nil {
			return "", err
		}
		body = translated + fmt.Sprintf(" OFFSET %d", off)
	}
	return body, nil
}

// ExtractTableName extracts the primary table name from a query
func (p *SQLParser) ExtractTableName(query string) (string, error) {
	stmt, err := p.parser.Parse(query)
	if err != nil {
		return "", errors.Wrap(err, "failed to parse SQL")
	}

	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return "", errors.New("only SELECT statements are supported")
	}

	if len(selectStmt.From) == 0 {
		return "", errors.New("no FROM clause found")
	}

	firstTable := selectStmt.From[0]
	if aliased, ok := firstTable.(*sqlparser.AliasedTableExpr); ok {
		tn, ok := aliased.Expr.(sqlparser.TableName)
		if !ok {
			return "", errors.New("could not extract table name")
		}
		// The bare table name only, schema prefix dropped. This string is what
		// the SQL writer stamps into CREATE/INSERT/LOCK and what shard-key
		// detection matches against information_schema's TABLE_NAME, and both
		// must be the unqualified identifier: keeping a `db`.`tbl` here is what
		// previously made the connection's own database get prefixed a second
		// time (Error 1146: table 'db.db.tbl' doesn't exist).
		return tn.Name.String(), nil
	}

	return "", errors.New("could not extract table name")
}

// ExtractTableRef returns the two parts of the single table a SELECT reads from:
// the schema qualifier ("" when the query did not name one) and the bare table
// name. Export needs both: the emitted dump always references the bare table so
// it loads into whatever database it is pointed at, while the parallel path's
// shard-key probe and statistics lookups have to run against the schema the query
// actually named, which is not always the connection's --database.
func (p *SQLParser) ExtractTableRef(query string) (schema, name string, err error) {
	stmt, err := p.parser.Parse(query)
	if err != nil {
		return "", "", errors.Wrap(err, "failed to parse SQL")
	}

	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return "", "", errors.New("only SELECT statements are supported")
	}
	if len(selectStmt.From) == 0 {
		return "", "", errors.New("no FROM clause found")
	}

	aliased, ok := selectStmt.From[0].(*sqlparser.AliasedTableExpr)
	if !ok {
		return "", "", errors.New("could not extract table name")
	}
	tn, ok := aliased.Expr.(sqlparser.TableName)
	if !ok {
		return "", "", errors.New("could not extract table name")
	}
	return tn.Qualifier.String(), tn.Name.String(), nil
}

// SimpleTableName returns the single concrete table a SELECT reads from. SQL
// export needs this: the generated file carries CREATE TABLE plus INSERT
// statements aimed at one real table, so a join, CTE, or derived-table result
// has no table to describe. Any query that is not a plain single-table SELECT
// is rejected with an actionable error.
func (p *SQLParser) SimpleTableName(query string) (string, error) {
	stmt, err := p.parser.Parse(query)
	if err != nil {
		return "", errors.Wrap(err, "failed to parse SQL")
	}

	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return "", sqlExportShapeError("the query is not a plain SELECT statement")
	}
	if selectStmt.With != nil {
		return "", sqlExportShapeError("the query uses a WITH (CTE) clause")
	}
	if len(selectStmt.From) == 0 {
		return "", sqlExportShapeError("the query has no FROM clause")
	}
	if hasJoin, desc := p.checkJoin(selectStmt.From); hasJoin {
		return "", sqlExportShapeError(desc)
	}

	aliased, ok := selectStmt.From[0].(*sqlparser.AliasedTableExpr)
	if !ok {
		return "", sqlExportShapeError("FROM is not a plain table name")
	}
	tn, ok := aliased.Expr.(sqlparser.TableName)
	if !ok {
		// Subquery / derived table, or a parenthesised join expression.
		return "", sqlExportShapeError("FROM reads from a subquery instead of a table")
	}
	// Bare table name: any schema qualifier is dropped for the same reason
	// ExtractTableName drops it (the dump references the table, not db.tbl, and
	// re-attaching the connection's own database is the Error 1146 bug). The
	// qualifier is still available to callers that need it via ExtractTableRef.
	return tn.Name.String(), nil
}

// sqlExportShapeError explains why a query cannot drive --format sql.
func sqlExportShapeError(reason string) error {
	return errors.Errorf("--format sql requires a single-table query (%s): the output file contains CREATE TABLE and INSERT statements for one table. Use --format del or --format parquet, or export a base table with --format sql", reason)
}

// HasComplexFeatures checks if the query has features that cannot be sharded
// without changing its result. Any hit degrades a parallel export to a single
// thread, which runs the query verbatim.
//
// The first group is top-level clauses vitess exposes as fields on Select.
// The second group is walked over the whole tree, because an aggregate,
// window function or subquery can hide in the select list, WHERE, FROM or a
// CTE body — checking only the top level would let a count(*) or a ROW_NUMBER()
// through, and a range-sharded count(*) returns one count per shard instead of
// one for the whole table (a silent wrong-answer bug, not just a slow path).
func (p *SQLParser) HasComplexFeatures(query string) (bool, string) {
	stmt, err := p.parser.Parse(query)
	if err != nil {
		return true, "unparseable query"
	}

	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return true, "not a SELECT statement"
	}

	if selectStmt.With != nil {
		return true, "WITH (CTE) clause"
	}
	if selectStmt.GroupBy != nil {
		return true, "GROUP BY clause"
	}
	if selectStmt.Having != nil {
		return true, "HAVING clause"
	}
	if selectStmt.Distinct {
		return true, "DISTINCT clause"
	}
	if selectStmt.Limit != nil {
		return true, "LIMIT clause"
	}
	if selectStmt.Lock != 0 {
		return true, "row-locking clause (FOR UPDATE / LOCK IN SHARE MODE)"
	}

	// Check for JOIN (explicit or implicit)
	if hasJoin, desc := p.checkJoin(selectStmt.From); hasJoin {
		return true, desc
	}

	// Tree-wide features. Walk returns false to stop descending a matched node;
	// we still walk on so a deterministic feature name wins regardless of the
	// AST traversal order (window wins over aggregate, then subquery).
	var aggr, window, subquery bool
	_ = sqlparser.Walk(func(node sqlparser.SQLNode) (bool, error) {
		switch node.(type) {
		case *sqlparser.Subquery, *sqlparser.DerivedTable:
			subquery = true
			return false, nil
		case *sqlparser.OverClause:
			window = true
			return false, nil
		}
		// An aggregate used as a window function (e.g. SUM(v) OVER ...) is both
		// an AggrFunc and a WindowFunc; classify it as a window so the reported
		// feature matches the reason it must degrade.
		if wf, ok := node.(sqlparser.WindowFunc); ok && wf.GetOverClause() != nil {
			window = true
			return false, nil
		}
		if _, ok := node.(sqlparser.AggrFunc); ok {
			aggr = true
			return false, nil
		}
		return true, nil
	}, stmt)
	if window {
		return true, "window function (OVER clause)"
	}
	if aggr {
		return true, "aggregate function"
	}
	if subquery {
		return true, "subquery"
	}

	return false, ""
}

// HasOrderBy reports whether the query carries a top-level ORDER BY clause.
//
// A parallel export cuts the result into key ranges and concatenates the shards
// in range order, so it cannot honour an arbitrary user ORDER BY: the single
// writer would emit the sharding key's order, not the one the user asked for.
// The exporter therefore falls back to a single-threaded run, which executes
// the query verbatim and preserves the requested order. This closes the gap
// where the two paths disagreed — see orderByShardKey, which sets the shard-key
// order on the sharded path.
//
// Only the top-level ORDER BY counts: a subquery's ORDER BY does not order the
// rows the outer SELECT returns, so it does not force a fallback. A statement
// that is not a SELECT, or that cannot be parsed, returns false here — the
// existing HasComplexFeatures check refuses those shapes before this method is
// consulted, so this never silently accepts an invalid statement.
func (p *SQLParser) HasOrderBy(query string) bool {
	stmt, err := p.parser.Parse(query)
	if err != nil {
		return false
	}
	selectStmt, ok := stmt.(*sqlparser.Select)
	if !ok {
		return false
	}
	return len(selectStmt.OrderBy) > 0
}

// checkJoin detects explicit JOIN and implicit multi-table FROM
func (p *SQLParser) checkJoin(from sqlparser.TableExprs) (bool, string) {
	// Implicit JOIN: FROM table1, table2 (multiple tables in FROM)
	if len(from) > 1 {
		return true, "multi-table FROM (implicit JOIN)"
	}

	// Explicit JOIN: check for JoinTableExpr in AST
	for _, tableExpr := range from {
		if p.containsJoin(tableExpr) {
			return true, "JOIN clause"
		}
	}

	return false, ""
}

// containsJoin recursively checks if a TableExpr contains a JOIN
func (p *SQLParser) containsJoin(expr sqlparser.TableExpr) bool {
	switch t := expr.(type) {
	case *sqlparser.JoinTableExpr:
		return true
	case *sqlparser.AliasedTableExpr:
		return false
	case *sqlparser.ParenTableExpr:
		for _, e := range t.Exprs {
			if p.containsJoin(e) {
				return true
			}
		}
	}
	return false
}
