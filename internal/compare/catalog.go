package compare

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/pkg/errors"
)

// ReadTable reads one table's structure from the engine's catalogue. Each
// engine has its own statement because no two catalogues spell columns or
// types alike; the shape they return is normalised here into Table.
//
// Unlike `list columns`, these statements select the length/precision/scale
// columns as well, because strict comparison needs the declared width. They
// also carry the engine's charset and collation, read from the same catalogue
// columns `list columns` uses: a difference there changes how values are stored
// and ordered even when the declared type is identical. That makes them new
// server-visible statements (contract face ⑤), which is why they live here in
// the compare package rather than reusing list.BuildQuery.
func ReadTable(ctx context.Context, db *sql.DB, engine, schema, table string) (Table, error) {
	e := normaliseEngine(engine)
	t := Table{Engine: e, Schema: schema, Name: table}

	colsSQL, colsArgs, scanCol, err := columnQuery(e, schema, table)
	if err != nil {
		return t, err
	}
	idxSQL, idxArgs, scanIdx, err := indexQuery(e, schema, table)
	if err != nil {
		return t, err
	}

	// PostgreSQL and GaussDB speak $1/$2, not MySQL's ?. The query builders
	// use ? uniformly (DM and MySQL accept it), so rewrite for the two drivers
	// that need ordinals. The arg order already matches placeholder order.
	if e == string(backend.EnginePG) || e == string(backend.EngineGauss) {
		colsSQL = questionToDollar(colsSQL)
		idxSQL = questionToDollar(idxSQL)
	}

	attrSQL, attrArgs, err := tableAttrQuery(e, schema, table)
	if err != nil {
		return t, err
	}

	cols, err := readColumns(ctx, db, colsSQL, colsArgs, scanCol)
	if err != nil {
		return t, errors.Wrap(err, "failed to read columns")
	}
	t.Cols = cols

	idx, err := readIndexes(ctx, db, idxSQL, idxArgs, scanIdx)
	if err != nil {
		return t, errors.Wrap(err, "failed to read indexes")
	}
	t.Idx = idx

	// Table-level attributes come from a third catalogue statement. PG/Gauss
	// need the same ? -> $n rewrite as the other two queries. A missing row is
	// not an error (some engines hide the attribute from this catalog): the
	// empty value lets the comparison grade it as a vocabulary gap.
	if e == string(backend.EnginePG) || e == string(backend.EngineGauss) {
		attrSQL = questionToDollar(attrSQL)
	}
	attr, err := readTableAttrs(ctx, db, attrSQL, attrArgs, scanTableAttrs)
	if err != nil {
		return t, errors.Wrap(err, "failed to read table attributes")
	}
	t.Charset, t.Collation, t.Comment = attr.Charset, attr.Collation, attr.Comment
	// No database has a zero-column table. An empty column set therefore means
	// the reference named no table (or the catalogue hides it from this user),
	// which must be reported as an error, not silently compared as an empty
	// structure — otherwise a typo looks like a table with every column missing.
	if len(t.Cols) == 0 {
		return t, errors.Errorf("table %s.%s not found in catalogue", schema, table)
	}
	return t, nil
}

// questionToDollar rewrites each ? to $n, numbered left to right. The compare
// statements carry no literal question marks and their ? count equals their
// arg count, so a plain scan is correct.
func questionToDollar(q string) string {
	var b strings.Builder
	n := 0
	for _, ch := range q {
		if ch == '?' {
			n++
			b.WriteString("$")
			b.WriteString(strconv.Itoa(n))
		} else {
			b.WriteRune(ch)
		}
	}
	return b.String()
}

// row is one result row as the catalogue spelled it.
type row = []sql.NullString

type colScanner func(row) (Column, error)
type idxScanner func(row) (Index, error)

// tableAttrs carries the three table-level attributes in the same normalised
// vocabulary across engines: charset, collation and comment. Every engine's
// query projects these three columns; an attribute the engine does not expose
// is an empty string, which the comparison grades as a vocabulary gap.
type tableAttrs struct {
	Charset   string
	Collation string
	Comment   string
}

// scanTableAttrs reads the uniform (charset, collation, comment) projection.
func scanTableAttrs(r row) tableAttrs {
	return tableAttrs{Charset: text(r, 0), Collation: text(r, 1), Comment: text(r, 2)}
}

// readTableAttrs runs the table-attribute query, which returns at most one
// row. An absent row is normal (the catalog hides the attribute) and yields a
// zero value rather than an error.
func readTableAttrs(ctx context.Context, db *sql.DB, q string, args []any, scan func(row) tableAttrs) (tableAttrs, error) {
	rows, err := queryRows(ctx, db, q, args)
	if err != nil {
		return tableAttrs{}, err
	}
	if len(rows) == 0 {
		return tableAttrs{}, nil
	}
	return scan(rows[0]), nil
}

func readColumns(ctx context.Context, db *sql.DB, q string, args []any, s colScanner) ([]Column, error) {
	rows, err := queryRows(ctx, db, q, args)
	if err != nil {
		return nil, err
	}
	out := make([]Column, 0, len(rows))
	for _, r := range rows {
		c, err := s(r)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func readIndexes(ctx context.Context, db *sql.DB, q string, args []any, s idxScanner) ([]Index, error) {
	rows, err := queryRows(ctx, db, q, args)
	if err != nil {
		return nil, err
	}
	// One index key returns one row per column; fold them into one Index. The
	// queries order by (index name, seq) so both the name grouping and the key
	// order come straight from the result set.
	out := make([]Index, 0)
	byName := map[string]int{}
	for _, r := range rows {
		ix, err := s(r)
		if err != nil {
			return nil, err
		}
		k := strings.ToLower(ix.Name)
		if pos, ok := byName[k]; ok {
			out[pos].Cols = append(out[pos].Cols, ix.Cols...)
		} else {
			byName[k] = len(out)
			out = append(out, ix)
		}
	}
	return out, nil
}

func queryRows(ctx context.Context, db *sql.DB, q string, args []any) ([]row, error) {
	common.LogInteractionSQL(q, args...)
	rs, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, errors.Wrap(err, "catalogue query failed")
	}
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		return nil, errors.Wrap(err, "failed to read catalogue columns")
	}
	var out []row
	for rs.Next() {
		vals := make([]sql.NullString, len(cols))
		dest := make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rs.Scan(dest...); err != nil {
			return nil, errors.Wrap(err, "failed to read catalogue row")
		}
		out = append(out, vals)
	}
	if err := rs.Err(); err != nil {
		return nil, errors.Wrap(err, "catalogue query failed")
	}
	return out, nil
}

// --- shared scanner helpers -------------------------------------------------

func text(r row, i int) string {
	if i >= len(r) || !r[i].Valid {
		return ""
	}
	return r[i].String
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// buildType reconstructs a comparable type word from the catalogue's separate
// type and width columns. MySQL already carries its width in COLUMN_TYPE; the
// others report it in dedicated columns.
func buildType(word, width, precision, scale string) string {
	word = strings.TrimSpace(word)
	if word == "" {
		return ""
	}
	w := strings.TrimSpace(width)
	p := strings.TrimSpace(precision)
	s := strings.TrimSpace(scale)
	family := canon(word).Family

	var args string
	switch {
	case strings.HasPrefix(family, "string") || strings.HasPrefix(family, "binary"):
		if w != "" {
			args = w
		}
	case family == "decimal":
		if p != "" {
			args = p
			if s != "" {
				args += "," + s
			}
		}
	case family == "float":
		if p != "" {
			args = p
			if s != "" {
				args += "," + s
			}
		}
	default:
		// For integer/date/time types a width is a display artifact; ignore it.
	}
	// MySQL's COLUMN_TYPE already embeds "(...)"; don't append a second one.
	if strings.Contains(word, "(") {
		return word
	}
	if args == "" {
		return word
	}
	return word + "(" + args + ")"
}

// --- MySQL ------------------------------------------------------------------

func mysqlColumnQuery(schema, table string) (string, []any, colScanner) {
	q := "SELECT COLUMN_NAME, ORDINAL_POSITION, COLUMN_TYPE, IS_NULLABLE," +
		" COLUMN_DEFAULT, COLUMN_KEY, EXTRA, COLUMN_COMMENT," +
		" CHARACTER_SET_NAME, COLLATION_NAME" +
		" FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?" +
		" ORDER BY ORDINAL_POSITION"
	return q, []any{schema, table}, func(r row) (Column, error) {
		return Column{
			Name: text(r, 0), Ordinal: atoi(text(r, 1)), Type: text(r, 2),
			Nullable: text(r, 3), Default: text(r, 4), Key: text(r, 5),
			Extra: text(r, 6), Comment: text(r, 7),
			Charset: text(r, 8), Collation: text(r, 9),
		}, nil
	}
}

func mysqlIndexQuery(schema, table string) (string, []any, idxScanner) {
	q := "SELECT INDEX_NAME, NON_UNIQUE, SEQ_IN_INDEX, COLUMN_NAME" +
		" FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?" +
		" ORDER BY INDEX_NAME, SEQ_IN_INDEX"
	return q, []any{schema, table}, indexGroupScanner(0, 1, 2, 3)
}

// --- PostgreSQL / GaussDB ---------------------------------------------------

// pgColumnQuery serves both pg and gauss: information_schema columns carries
// the width columns both report. current_schema() scopes to the connection's
// search_path, matching `list columns` on these engines.
func pgColumnQuery(schema, table string) (string, []any, colScanner) {
	q := "SELECT c.column_name, c.ordinal_position," +
		" CASE WHEN c.data_type = 'character varying' THEN 'varchar'" +
		"      WHEN c.data_type = 'character' THEN 'char'" +
		"      WHEN c.data_type = 'double precision' THEN 'double'" +
		"      WHEN c.data_type = 'timestamp without time zone' THEN 'timestamp'" +
		"      WHEN c.data_type = 'timestamp with time zone' THEN 'timestamptz'" +
		"      ELSE c.data_type END," +
		" c.character_maximum_length, c.numeric_precision, c.numeric_scale," +
		" c.is_nullable, c.column_default," +
		" CASE WHEN pk.column_name IS NOT NULL THEN 'PRI' WHEN uq.column_name IS NOT NULL THEN 'UNI' ELSE '' END," +
		" CASE WHEN c.is_identity = 'YES' THEN 'auto_increment' WHEN c.is_generated = 'ALWAYS' THEN 'VIRTUAL GENERATED' ELSE '' END, ''," +
		// The database encoding is not a column property. PG has no per-column
		// charset, so report it only for character columns -- exactly where
		// MySQL's CHARACTER_SET_NAME is non-NULL. Leaving it on every column
		// makes id/qty look like "(none) vs UTF8" Word noise on every compare.
		" CASE WHEN c.data_type IN ('character varying', 'character', 'text', 'citext', 'name')" +
		" THEN (SELECT pg_catalog.pg_encoding_to_char(encoding) FROM pg_catalog.pg_database WHERE datname = current_database())" +
		" ELSE '' END," +
		" COALESCE(c.collation_name, '')" +
		" FROM information_schema.columns c" +
		" LEFT JOIN (" +
		"  SELECT kcu.table_schema, kcu.table_name, kcu.column_name" +
		"  FROM information_schema.table_constraints tc" +
		"  JOIN information_schema.key_column_usage kcu" +
		"    ON kcu.constraint_name = tc.constraint_name AND kcu.table_schema = tc.table_schema" +
		"  WHERE tc.constraint_type = 'PRIMARY KEY') pk" +
		"  ON pk.table_schema = c.table_schema AND pk.table_name = c.table_name AND pk.column_name = c.column_name" +
		" LEFT JOIN (" +
		"  SELECT kcu.table_schema, kcu.table_name, kcu.column_name" +
		"  FROM information_schema.table_constraints tc" +
		"  JOIN information_schema.key_column_usage kcu" +
		"    ON kcu.constraint_name = tc.constraint_name AND kcu.table_schema = tc.table_schema" +
		"  WHERE tc.constraint_type = 'UNIQUE') uq" +
		"  ON uq.table_schema = c.table_schema AND uq.table_name = c.table_name AND uq.column_name = c.column_name" +
		" WHERE c.table_catalog = ? AND c.table_schema = current_schema() AND c.table_name = ?" +
		" ORDER BY c.ordinal_position"
	return q, []any{schema, table}, func(r row) (Column, error) {
		return Column{
			Name: text(r, 0), Ordinal: atoi(text(r, 1)),
			Type:     buildType(text(r, 2), text(r, 3), text(r, 4), text(r, 5)),
			Nullable: text(r, 6), Default: text(r, 7), Key: text(r, 8),
			Extra: text(r, 9), Comment: text(r, 10),
			Charset: text(r, 11), Collation: text(r, 12),
		}, nil
	}
}

func pgIndexQuery(schema, table string) (string, []any, idxScanner) {
	// The ordinal of each key column is recovered with generate_subscripts,
	// the form that works on GaussDB's 9.2 kernel as well as PostgreSQL.
	q := "SELECT s.indexrelname, s.non_unique, s.ord + 1, a.attname" +
		" FROM (" +
		" SELECT i.relname AS indexrelname," +
		"  CASE WHEN ix.indisunique THEN 0 ELSE 1 END AS non_unique," +
		"  generate_subscripts(ix.indkey, 1) AS ord," +
		"  ix.indkey AS indkey, c.oid AS relid" +
		" FROM pg_catalog.pg_index ix" +
		" JOIN pg_catalog.pg_class c ON c.oid = ix.indrelid" +
		" JOIN pg_catalog.pg_class i ON i.oid = ix.indexrelid" +
		" JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace" +
		" WHERE n.nspname = current_schema() AND c.relname = ?" +
		" ) s" +
		" JOIN pg_catalog.pg_attribute a ON a.attrelid = s.relid AND a.attnum = s.indkey[s.ord]" +
		" ORDER BY s.indexrelname, s.ord"
	return q, []any{table}, indexGroupScanner(0, 1, 2, 3)
}

// --- Dameng -----------------------------------------------------------------

func dmColumnQuery(schema, table string) (string, []any, colScanner) {
	q := "SELECT COLUMN_NAME, COLUMN_ID, DATA_TYPE, DATA_LENGTH, DATA_PRECISION," +
		" DATA_SCALE, NULLABLE, DATA_DEFAULT, '', '', '', '', ''" +
		" FROM SYS.DBA_TAB_COLUMNS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ?" +
		" ORDER BY COLUMN_ID"
	return q, []any{schema, table}, func(r row) (Column, error) {
		return Column{
			Name: text(r, 0), Ordinal: atoi(text(r, 1)),
			Type:     buildType(text(r, 2), text(r, 3), text(r, 4), text(r, 5)),
			Nullable: text(r, 6), Default: text(r, 7), Key: text(r, 8),
			Extra: text(r, 9), Comment: text(r, 10),
			Charset: text(r, 11), Collation: text(r, 12),
		}, nil
	}
}

func dmIndexQuery(schema, table string) (string, []any, idxScanner) {
	q := "SELECT i.INDEX_NAME, CASE WHEN i.UNIQUENESS = 'UNIQUE' THEN 0 ELSE 1 END," +
		" ic.COLUMN_POSITION, ic.COLUMN_NAME" +
		" FROM SYS.DBA_INDEXES i" +
		" JOIN SYS.DBA_IND_COLUMNS ic ON i.OWNER = ic.INDEX_OWNER AND i.INDEX_NAME = ic.INDEX_NAME AND i.TABLE_NAME = ic.TABLE_NAME" +
		" WHERE UPPER(i.OWNER) = UPPER(?) AND i.TABLE_NAME = ?" +
		" ORDER BY i.INDEX_NAME, ic.COLUMN_POSITION"
	return q, []any{schema, table}, indexGroupScanner(0, 1, 2, 3)
}

// --- SQL Server -------------------------------------------------------------

func mssqlColumnQuery(schema, table string) (string, []any, colScanner) {
	q := "SELECT c.name, c.column_id, ty.name, c.max_length, c.precision, c.scale," +
		" c.is_nullable, '', '', COALESCE(c.is_identity, 0), ''," +
		" '', COALESCE(c.collation_name, '')" +
		" FROM sys.columns c" +
		" JOIN sys.objects o ON o.object_id = c.object_id" +
		" JOIN sys.schemas s ON s.schema_id = o.schema_id" +
		" JOIN sys.databases t ON t.name = DB_NAME()" +
		" JOIN sys.types ty ON ty.user_type_id = c.user_type_id" +
		" WHERE t.name = ? AND o.name = ?" +
		" ORDER BY c.column_id"
	return q, []any{schema, table}, func(r row) (Column, error) {
		return Column{
			Name: text(r, 0), Ordinal: atoi(text(r, 1)),
			Type:     buildType(text(r, 2), text(r, 3), text(r, 4), text(r, 5)),
			Nullable: text(r, 6), Default: text(r, 7), Key: text(r, 8),
			Extra: text(r, 9), Comment: text(r, 10),
			Charset: text(r, 11), Collation: text(r, 12),
		}, nil
	}
}

func mssqlIndexQuery(schema, table string) (string, []any, idxScanner) {
	q := "SELECT i.name, CASE WHEN i.is_unique = 1 THEN 0 ELSE 1 END," +
		" ic.key_ordinal, c.name" +
		" FROM sys.indexes i" +
		" JOIN sys.objects o ON o.object_id = i.object_id" +
		" JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id" +
		" JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id" +
		" WHERE DB_NAME() = ? AND o.name = ?" +
		" ORDER BY i.name, ic.key_ordinal"
	return q, []any{schema, table}, indexGroupScanner(0, 1, 2, 3)
}

// --- table-level attributes -------------------------------------------------

// The three table-level attributes are read in one statement per engine. Each
// projects the same (charset, collation, comment) triple; where an engine has
// no table-level notion of one attribute it projects an empty string. This
// keeps the comparison vocabulary uniform while staying faithful to what the
// catalog actually exposes.
//
// MySQL: TABLE_COLLATION is the table's charset+collation and TABLE_COMMENT
//   its comment. MySQL has no separate table charset column, so the charset is
//   derived from the leading component of the collation (utf8mb4 in
//   utf8mb4_bin), which folds against PG's UTF8 via charsetAliases.
// PG/Gauss: charset is the database encoding (a database-level property, as
//   `list columns` reports); the comment comes from shobj_description (as
//   `list tables` reports). PG has no table-level collation, so collation is
//   empty. Scoped to current_schema.
// DM: DBA_TAB_COMMENTS holds the table comment; charset/collation are not
//   exposed at table level, so both are empty.
// MSSQL: sys.extended_properties (MS_Description, class=1, minor_id=0) holds
//   the table comment; charset/collation are database-level, so empty.

func mysqlTableAttrQuery(schema, table string) (string, []any) {
	// SUBSTRING_INDEX(collation, '_', 1) yields the charset: utf8mb4_bin ->
	// utf8mb4, latin1_swedish_ci -> latin1. A NULL collation (no default) is
	// coalesced to empty so both columns degrade to a Word, not a panic.
	q := "SELECT COALESCE(SUBSTRING_INDEX(TABLE_COLLATION, '_', 1), ''), COALESCE(TABLE_COLLATION, '')," +
		" COALESCE(TABLE_COMMENT, '')" +
		" FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?"
	return q, []any{schema, table}
}

func pgTableAttrQuery(_ string, table string) (string, []any) {
	q := "SELECT (SELECT pg_catalog.pg_encoding_to_char(encoding)" +
		" FROM pg_catalog.pg_database WHERE datname = current_database()), ''," +
		" COALESCE(pg_catalog.shobj_description(c.oid, 'pg_class'), '')" +
		" FROM pg_catalog.pg_class c" +
		" JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace" +
		" WHERE n.nspname = current_schema() AND c.relname = ? AND c.relkind IN ('r', 'p')"
	return q, []any{table}
}

func dmTableAttrQuery(schema, table string) (string, []any) {
	// Same scoping as dmColumnQuery: UPPER(OWNER) folds the caller's schema
	// case against DM's upper-case owner. TABLE_TYPE narrows to base tables.
	q := "SELECT '', '', COALESCE(COMMENTS, '')" +
		" FROM SYS.DBA_TAB_COMMENTS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ? AND TABLE_TYPE = 'TABLE'"
	return q, []any{schema, table}
}

func mssqlTableAttrQuery(schema, table string) (string, []any) {
	// SQL Server stores a table's MS_Description as an extended property with
	// class = 1 (object) and minor_id = 0 (the object itself, not a column).
	// Scoping mirrors mssqlColumnQuery: the caller's "schema" arg is really the
	// database name (t.name on sys.databases); do not filter sys.schemas by it.
	q := "SELECT '', '', CAST(COALESCE(ep.value, '') AS NVARCHAR(4000))" +
		" FROM sys.tables t" +
		" JOIN sys.databases d ON d.name = DB_NAME()" +
		" LEFT JOIN sys.extended_properties ep" +
		"  ON ep.major_id = t.object_id AND ep.class = 1 AND ep.minor_id = 0 AND ep.name = 'MS_Description'" +
		" WHERE d.name = ? AND t.name = ?"
	return q, []any{schema, table}
}

// tableAttrQuery dispatches the table-attribute statement by engine. The
// scanner is uniform (scanTableAttrs), so only the SQL and args vary.
func tableAttrQuery(e, schema, table string) (string, []any, error) {
	switch e {
	case string(backend.EngineMySQL):
		q, a := mysqlTableAttrQuery(schema, table)
		return q, a, nil
	case string(backend.EnginePG), string(backend.EngineGauss):
		q, a := pgTableAttrQuery(schema, table)
		return q, a, nil
	case string(backend.EngineDM):
		q, a := dmTableAttrQuery(schema, table)
		return q, a, nil
	case string(backend.EngineMSSQL):
		q, a := mssqlTableAttrQuery(schema, table)
		return q, a, nil
	default:
		return "", nil, errors.Errorf("unsupported engine %q for compare", e)
	}
}

// --- query dispatch ---------------------------------------------------------

func columnQuery(e, schema, table string) (string, []any, colScanner, error) {
	switch e {
	case string(backend.EngineMySQL):
		q, a, s := mysqlColumnQuery(schema, table)
		return q, a, s, nil
	case string(backend.EnginePG), string(backend.EngineGauss):
		q, a, s := pgColumnQuery(schema, table)
		return q, a, s, nil
	case string(backend.EngineDM):
		q, a, s := dmColumnQuery(schema, table)
		return q, a, s, nil
	case string(backend.EngineMSSQL):
		q, a, s := mssqlColumnQuery(schema, table)
		return q, a, s, nil
	default:
		return "", nil, nil, errors.Errorf("unsupported engine %q for compare", e)
	}
}

func indexQuery(e, schema, table string) (string, []any, idxScanner, error) {
	switch e {
	case string(backend.EngineMySQL):
		q, a, s := mysqlIndexQuery(schema, table)
		return q, a, s, nil
	case string(backend.EnginePG), string(backend.EngineGauss):
		q, a, s := pgIndexQuery(schema, table)
		return q, a, s, nil
	case string(backend.EngineDM):
		q, a, s := dmIndexQuery(schema, table)
		return q, a, s, nil
	case string(backend.EngineMSSQL):
		q, a, s := mssqlIndexQuery(schema, table)
		return q, a, s, nil
	default:
		return "", nil, nil, errors.Errorf("unsupported engine %q for compare", e)
	}
}

// indexGroupScanner folds one row per key column into one Index per name.
// The row order (by index name, then seq) guarantees an index's columns arrive
// together and in order.
func indexGroupScanner(nameIdx, uniqueIdx, seqIdx, colIdx int) idxScanner {
	return func(r row) (Index, error) {
		return Index{
			Name: text(r, nameIdx), NonUnique: text(r, uniqueIdx),
			Cols: []IndexCol{{Seq: atoi(text(r, seqIdx)), Column: text(r, colIdx)}},
		}, nil
	}
}
