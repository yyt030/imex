package sqlfuzz

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

const (
	// StratifyOrderAsc preserves the historical ascending discovery of distinct
	// stratum values (`ORDER BY col LIMIT k`).
	StratifyOrderAsc = "asc"
	// StratifyOrderRandom discovers stratum values randomly: OceanBase uses its
	// native `SAMPLE(p) SEED(seed) LIMIT k`, every other engine uses
	// `ORDER BY <random fn>(seed) LIMIT k`.
	StratifyOrderRandom = "random"

	// oceanBaseSamplePercent is the row-sampling ratio for OceanBase stratified
	// value discovery. LIMIT caps the result set regardless of the table size.
	oceanBaseSamplePercent = 10
)

// SampleOptions is the engine-independent description of one sampling pass.
// Rows keeps its historical meaning (LIMIT per table) when StratifyBy is
// empty; with stratified sampling it becomes the LIMIT per stratum, which is
// what makes a small account appear as often as a large one in the pools.
type SampleOptions struct {
	Tables         []string
	Rows           int
	StratifyBy     []string
	StratifyGroups int
	StratifyOrder  string // "asc" (default) or "random"
	SampleSeed     int64  // seed for random stratum discovery (0 = current time)
}

// Sample reads schema and sample values from the source database for the named
// tables. For each table it runs SELECT * FROM <table> LIMIT n, which works on
// every supported engine without dialect-specific catalogue queries. Column
// names come from rows.Columns(), canonical families from each DatabaseTypeName
// via the backend's MetadataKind, and values are folded to text.
//
// The same lower-cased column name across tables shares one pool, so a
// placeholder like #{id} can bind to any sampled id value regardless of which
// table it came from.
func Sample(ctx context.Context, db *sql.DB, engine string, tables []string, limit int) (*Sampler, error) {
	return SampleWithOptions(ctx, db, engine, SampleOptions{Tables: tables, Rows: limit})
}

// SampleWithOptions adds stratified sampling to the historical head sampling.
// When StratifyBy names columns, each column is handled independently: the
// distinct non-NULL values are discovered first (capped by StratifyGroups),
// then each stratum contributes up to Rows rows. This keeps small accounts in
// the value pools even when a large account dominates the table.
func SampleWithOptions(ctx context.Context, db *sql.DB, engine string, opts SampleOptions) (*Sampler, error) {
	return sampleWithQuerier(ctx, dbSampleQuerier{db: db}, engine, opts)
}

// sampleRows is the slice of *sql.Rows the sampler actually needs. Keeping it
// as an interface lets the stratification logic be unit-tested without a live
// database or a new test-only driver dependency.
type sampleRows interface {
	Columns() ([]string, error)
	ColumnTypes() ([]*sql.ColumnType, error)
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close() error
}

type sampleQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (sampleRows, error)
}

type dbSampleQuerier struct{ db *sql.DB }

func (q dbSampleQuerier) QueryContext(ctx context.Context, query string, args ...any) (sampleRows, error) {
	return q.db.QueryContext(ctx, query, args...)
}

type sampleBuilder struct {
	s          *Sampler
	seenCols   map[string]bool
	valueCount int
}

func newSampleBuilder() *sampleBuilder {
	return &sampleBuilder{
		s: &Sampler{
			Columns:    map[string][]string{},
			TypeFamily: map[string]string{},
		},
		seenCols: map[string]bool{},
	}
}

func (b *sampleBuilder) observeColumns(be backend.Backend, cols []string, cts []*sql.ColumnType) {
	families := familyList(be, cts)
	for i, c := range cols {
		lower := strings.ToLower(c)
		if lower == "" {
			continue
		}
		if !b.seenCols[lower] {
			b.s.ColumnNames = append(b.s.ColumnNames, c)
			b.seenCols[lower] = true
		}
		if i < len(families) && families[i] != "" {
			b.s.TypeFamily[lower] = families[i]
		}
	}
}

func (b *sampleBuilder) addRow(cols []string, vals []any) {
	for i, v := range vals {
		if i >= len(cols) {
			break
		}
		text := sampleText(v)
		if text == "" {
			continue
		}
		lower := strings.ToLower(cols[i])
		if lower == "" {
			continue
		}
		b.s.Columns[lower] = appendUnique(b.s.Columns[lower], text, 64)
		b.valueCount++
	}
}

func (b *sampleBuilder) consume(be backend.Backend, rows sampleRows) error {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	cts, _ := rows.ColumnTypes()
	b.observeColumns(be, cols, cts)

	vals := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		b.addRow(cols, vals)
	}
	return rows.Err()
}

func sampleWithQuerier(ctx context.Context, q sampleQuerier, engine string, opts SampleOptions) (*Sampler, error) {
	if opts.Rows <= 0 {
		opts.Rows = 50
	}
	if opts.StratifyGroups <= 0 {
		opts.StratifyGroups = 16
	}
	if opts.StratifyOrder == "" {
		opts.StratifyOrder = StratifyOrderAsc
	}
	if opts.StratifyOrder != StratifyOrderAsc && opts.StratifyOrder != StratifyOrderRandom {
		return nil, fmt.Errorf("unsupported --stratify-order %q: use asc or random", opts.StratifyOrder)
	}
	stratify := normalizeStratifyColumns(opts.StratifyBy)
	be := backend.Must(backend.Normalize(engine))
	b := newSampleBuilder()

	// OceanBase is reached over the MySQL wire protocol, so `SAMPLE(p) SEED(s)`
	// must only be emitted after the server identifies itself as OceanBase.
	// Plain MySQL rejects that syntax (ERROR 1064). The probe happens once per
	// sampling pass and only in random mode, keeping asc byte-for-byte stable.
	isOceanBase := opts.StratifyOrder == StratifyOrderRandom &&
		be.Engine() == backend.EngineMySQL && probeOceanBaseFlavor(ctx, q)
	seed := normalizeSampleSeed(opts.SampleSeed)

	for _, table := range opts.Tables {
		table = strings.TrimSpace(table)
		if table == "" {
			continue
		}
		if len(stratify) == 0 {
			query := headSampleSQL(be, table, opts.Rows)
			common.LogInteractionSQL(query)
			rows, err := q.QueryContext(ctx, query)
			if err != nil {
				return nil, fmt.Errorf("sample query for table %q: %w", table, err)
			}
			if err := b.consume(be, rows); err != nil {
				return nil, fmt.Errorf("sample table %q: %w", table, err)
			}
			continue
		}
		if err := sampleStratifiedTable(ctx, q, b, be, table, opts.Rows, opts.StratifyGroups, stratify, opts.StratifyOrder, seed, isOceanBase); err != nil {
			return nil, err
		}
	}

	if b.valueCount == 0 {
		return nil, fmt.Errorf("no sample values collected; check --sample-table and table contents")
	}
	return b.s, nil
}

func sampleStratifiedTable(ctx context.Context, q sampleQuerier, b *sampleBuilder, be backend.Backend, table string, rowsPerGroup, maxGroups int, stratify []string, order string, seed int64, isOceanBase bool) error {
	metaSQL := headSampleSQL(be, table, 1)
	common.LogInteractionSQL(metaSQL)
	rows, err := q.QueryContext(ctx, metaSQL)
	if err != nil {
		return fmt.Errorf("sample query for table %q: %w", table, err)
	}
	cols, cts, err := readSampleColumns(rows)
	if err != nil {
		return fmt.Errorf("sample columns for table %q: %w", table, err)
	}
	b.observeColumns(be, cols, cts)

	actualCols := make(map[string]string, len(cols))
	for _, c := range cols {
		if c != "" {
			actualCols[strings.ToLower(c)] = c
		}
	}
	for _, requested := range stratify {
		actual, ok := actualCols[strings.ToLower(requested)]
		if !ok {
			return fmt.Errorf("stratify column %q not found in table %q", requested, table)
		}
		groupSQL := distinctSampleSQL(be, table, actual, maxGroups, order, seed, isOceanBase)
		common.LogInteractionSQL(groupSQL)
		groupRows, err := q.QueryContext(ctx, groupSQL)
		if err != nil {
			return fmt.Errorf("stratify query for table %q column %q: %w", table, actual, err)
		}
		values, err := readDistinctValues(groupRows)
		if err != nil {
			return fmt.Errorf("stratify values for table %q column %q: %w", table, actual, err)
		}
		for _, value := range values {
			stratumSQL, args := stratumSampleSQL(be, table, actual, rowsPerGroup, value)
			common.LogInteractionSQL(stratumSQL, args...)
			rows, err := q.QueryContext(ctx, stratumSQL, args...)
			if err != nil {
				return fmt.Errorf("sample query for table %q stratum %s=%s: %w", table, actual, sampleText(value), err)
			}
			if err := b.consume(be, rows); err != nil {
				return fmt.Errorf("sample table %q stratum %s=%s: %w", table, actual, sampleText(value), err)
			}
		}
	}
	return nil
}

func readSampleColumns(rows sampleRows) ([]string, []*sql.ColumnType, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	cts, _ := rows.ColumnTypes()
	return cols, cts, rows.Err()
}

func readDistinctValues(rows sampleRows) ([]any, error) {
	defer rows.Close()
	if _, err := rows.Columns(); err != nil {
		return nil, err
	}
	var values []any
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if v == nil {
			continue
		}
		values = append(values, cloneSampleValue(v))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func cloneSampleValue(v any) any {
	if raw, ok := v.([]byte); ok {
		return append([]byte(nil), raw...)
	}
	return v
}

func normalizeStratifyColumns(columns []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range columns {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		lower := strings.ToLower(c)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, c)
	}
	return out
}

func headSampleSQL(be backend.Backend, table string, limit int) string {
	return fmt.Sprintf("SELECT * FROM %s LIMIT %d", be.QuoteIdent(table), limit)
}

func distinctSampleSQL(be backend.Backend, table, column string, limit int, order string, seed int64, isOceanBase bool) string {
	quoted := be.QuoteIdent(column)
	quotedTable := be.QuoteIdent(table)
	if order == StratifyOrderRandom {
		if isOceanBase {
			// OceanBase requires SAMPLE immediately after the table name; the
			// client-side readDistinctValues drops NULL values. LIMIT is pushed
			// into TABLE ROW SAMPLE SCAN, so the result set stays bounded.
			return fmt.Sprintf("SELECT DISTINCT %s FROM %s SAMPLE(%d) SEED(%d) LIMIT %d",
				quoted, quotedTable, oceanBaseSamplePercent, seed, limit)
		}
		return fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE %s IS NOT NULL ORDER BY %s LIMIT %d",
			quoted, quotedTable, quoted, randomOrderExpr(be, seed), limit)
	}
	return fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE %s IS NOT NULL ORDER BY %s LIMIT %d",
		quoted, quotedTable, quoted, quoted, limit)
}

// randomOrderExpr returns the engine's random ordering expression for
// non-OceanBase stratified value discovery. Only the MySQL family accepts a
// seed inline; PostgreSQL/GaussDB, Dameng and SQL Server use unseeded
// functions (RANDOM()/RAND()/NEWID()), so their random discovery is not
// seed-reproducible.
func randomOrderExpr(be backend.Backend, seed int64) string {
	switch be.Engine() {
	case backend.EngineMySQL:
		return fmt.Sprintf("RAND(%d)", seed)
	case backend.EnginePG, backend.EngineGauss:
		return "RANDOM()"
	case backend.EngineDM:
		return "RAND()"
	case backend.EngineMSSQL:
		return "NEWID()"
	default:
		return "RAND()"
	}
}

// probeOceanBaseFlavor sends the shared VERSION() probe through the sampler's
// buffered querier and classifies the result with config.ParseFlavor — the same
// identity rule backend.DetectFlavor uses for cmd. The thin wrapper exists only
// because sampleQuerier's QueryContext returns sampleRows rather than *sql.Rows,
// so it cannot satisfy a *sql.DB-shaped QueryRowContext interface.
func probeOceanBaseFlavor(ctx context.Context, q sampleQuerier) bool {
	common.LogInteractionSQL(backend.VersionProbeSQL)
	rows, err := q.QueryContext(ctx, backend.VersionProbeSQL)
	if err != nil {
		return false
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil || len(cols) == 0 || !rows.Next() {
		return false
	}
	var v any
	if err := rows.Scan(&v); err != nil {
		return false
	}
	return config.ParseFlavor(sampleText(v)).IsOceanBase()
}

// normalizeSampleSeed folds a user seed into [0, 2^32-1], the range accepted
// by OceanBase SAMPLE(...).SEED(...), and derives a time-based seed when 0.
func normalizeSampleSeed(seed int64) int64 {
	if seed == 0 {
		return time.Now().UnixNano() & 0x7fffffff
	}
	if seed < 0 {
		seed = -seed
	}
	return seed & 0xffffffff
}

func stratumSampleSQL(be backend.Backend, table, column string, limit int, value any) (string, []any) {
	query := fmt.Sprintf("SELECT * FROM %s WHERE %s = %s LIMIT %d",
		be.QuoteIdent(table), be.QuoteIdent(column), be.PlaceholderList(1, 1), limit)
	return query, []any{value}
}

// familyList maps a row's column types to canonical family words. It uses the
// driver's raw DatabaseTypeName first (refineFamily), which keeps DECIMAL,
// FLOAT and BOOL distinct — the backend's MetadataKind deliberately folds all
// of them into KindNumber and cannot drive type-aware literal fallback. The
// coarse classifier is kept as a safety net for type words the refinement
// table does not know yet.
func familyList(be backend.Backend, cts []*sql.ColumnType) []string {
	families := make([]string, len(cts))
	for i, ct := range cts {
		if ct == nil {
			continue
		}
		raw := ct.DatabaseTypeName()
		if fam := refineFamily(raw); fam != "" {
			families[i] = fam
			continue
		}
		families[i] = kindFamily(be.MetadataKind(raw))
	}
	return families
}

// normalizeTypeWord folds a driver DatabaseTypeName into the spelling used by
// refineFamilyWords: upper case, no "UNSIGNED " prefix, no "(n)/(p,s)" suffix,
// single spaces. This is the same shape backend.baseTypeName uses, extended to
// collapse internal whitespace so "DOUBLE  PRECISION" and "DOUBLE PRECISION"
// reach the same entry.
func normalizeTypeWord(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "UNSIGNED ")
	// Strip length/precision suffixes wherever they occur, keeping any trailing
	// qualifier: "timestamp(6) with time zone" -> "TIMESTAMP WITH TIME ZONE",
	// "decimal(10,2)" -> "DECIMAL". A bare "(" with no ")" truncates defensively.
	for {
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		rel := strings.IndexByte(s[open:], ')')
		if rel < 0 {
			s = s[:open]
			break
		}
		s = s[:open] + s[open+rel+1:]
	}
	return strings.Join(strings.Fields(s), " ")
}

// refineFamilyWords maps a normalised driver type word to a generator family.
// It deliberately spans every supported engine's spelling (MySQL's INT4 and
// PostgreSQL's INT4, MSSQL's DATETIME2, Dameng's BINARY_DOUBLE, ...) so that
// the same table drives literal fallback no matter which engine was sampled.
// The value words are the families understood by asLiteral/fallbackLiteral.
var refineFamilyWords = map[string]string{
	// integers
	"TINYINT": "integer", "SMALLINT": "integer", "MEDIUMINT": "integer",
	"INT": "integer", "INTEGER": "integer", "BIGINT": "integer",
	"INT1": "integer", "INT2": "integer", "INT4": "integer", "INT8": "integer",
	"SERIAL": "integer", "SERIAL2": "integer", "SERIAL4": "integer", "SERIAL8": "integer",
	"SMALLSERIAL": "integer", "BIGSERIAL": "integer", "BIT": "integer",
	// year
	"YEAR": "year",
	// fixed-point decimals
	"DECIMAL": "decimal", "DEC": "decimal", "NUMERIC": "decimal",
	"MONEY": "decimal", "SMALLMONEY": "decimal",
	// floating point
	"FLOAT": "float", "FLOAT4": "float", "FLOAT8": "float",
	"DOUBLE": "float", "DOUBLE PRECISION": "float", "REAL": "float",
	"BINARY_FLOAT": "float", "BINARY_DOUBLE": "float",
	// booleans
	"BOOL": "bool", "BOOLEAN": "bool",
	// dates
	"DATE": "date",
	// times
	"TIME": "time", "TIMETZ": "time",
	"TIME WITHOUT TIME ZONE": "time", "TIME WITH TIME ZONE": "time",
	// timestamps
	"DATETIME": "timestamp", "DATETIME2": "timestamp", "SMALLDATETIME": "timestamp",
	"TIMESTAMP": "timestamp", "TIMESTAMPTZ": "timestamp",
	"TIMESTAMP WITHOUT TIME ZONE": "timestamp", "TIMESTAMP WITH TIME ZONE": "timestamp",
	// binary (still quoted text for predicates; value text comes from sampling)
	"BINARY": "binary", "VARBINARY": "binary", "BLOB": "binary",
	"TINYBLOB": "binary", "MEDIUMBLOB": "binary", "LONGBLOB": "binary",
	"LONG": "binary", "LONG RAW": "binary", "BYTEA": "binary",
	"IMAGE": "binary", "RAW": "binary", "GEOMETRY": "binary", "GEOGRAPHY": "binary",
	// text-shaped types that must not be mistaken for numbers
	"CHAR": "string", "VARCHAR": "string", "VARCHAR2": "string",
	"NCHAR": "string", "NVARCHAR": "string", "TEXT": "string",
	"TINYTEXT": "string", "MEDIUMTEXT": "string", "LONGTEXT": "string",
	"CLOB": "string", "NCLOB": "string", "ENUM": "string", "SET": "string",
	"UUID": "string", "JSON": "string", "XML": "string",
}

// refineFamily returns the refined family for a driver type word, or "" when
// the word is unknown (the caller then falls back to the coarse classifier).
func refineFamily(dbTypeName string) string {
	return refineFamilyWords[normalizeTypeWord(dbTypeName)]
}

// kindFamily maps the backend's ColumnKind to a generator family word. The
// kinds are deliberately coarse (no bool/binary split), which is fine: the
// generator only needs integer-vs-string to build a valid literal fallback,
// and real sample values are used whenever the column has data.
func kindFamily(kind common.ColumnKind) string {
	switch kind {
	case common.KindNumber:
		return "integer"
	case common.KindDate:
		return "date"
	case common.KindTime:
		return "time"
	case common.KindTimestamp, common.KindTimestampTZ:
		return "timestamp"
	case common.KindYear:
		return "integer"
	default:
		return "string"
	}
}

func sampleText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case []byte:
		return strings.TrimSpace(string(x))
	default:
		// Reuse the numeric/bool folding used elsewhere so a sampled int does
		// not arrive with a driver-specific wrapper.
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

// SamplerJSON renders a sampler snapshot as the canonical JSON bytes used by
// every snapshot file: two-space indent, trailing newline. SaveSampler and the
// `sqlfuzz sample` command both use it so file and stdout output are identical.
func SamplerJSON(s *Sampler) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// SaveSampler writes a sampler snapshot as JSON so gen can run fully offline:
// a fixed sample file makes generation byte-for-byte reproducible without a DB.
func SaveSampler(path string, s *Sampler) error {
	b, err := SamplerJSON(s)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0644)
}

// LoadSampler reads a sampler snapshot written by SaveSampler.
func LoadSampler(path string) (*Sampler, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := LoadSamplerBytes(b)
	if err != nil {
		return nil, fmt.Errorf("sample file %s: %w", path, err)
	}
	return s, nil
}

// LoadSamplerBytes decodes a sampler snapshot from JSON bytes. It backs both
// LoadSampler and tests that exercise the sample -> gen snapshot contract.
func LoadSamplerBytes(b []byte) (*Sampler, error) {
	var s Sampler
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func appendUnique(pool []string, v string, cap int) []string {
	for _, existing := range pool {
		if existing == v {
			return pool
		}
	}
	if len(pool) >= cap {
		return pool
	}
	return append(pool, v)
}
