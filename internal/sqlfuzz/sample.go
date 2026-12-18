package sqlfuzz

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
)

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
	if limit <= 0 {
		limit = 50
	}
	be := backend.Must(backend.Normalize(engine))
	s := &Sampler{
		Columns:    map[string][]string{},
		TypeFamily: map[string]string{},
	}
	seenCols := map[string]bool{}
	for _, table := range tables {
		table = strings.TrimSpace(table)
		if table == "" {
			continue
		}
		q := fmt.Sprintf("SELECT * FROM %s LIMIT %d", be.QuoteIdent(table), limit)
		common.LogInteractionSQL(q)
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("sample query for table %q: %w", table, err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("sample columns for table %q: %w", table, err)
		}
		cts, _ := rows.ColumnTypes()
		families := familyList(be, cts)
		for i, c := range cols {
			lower := strings.ToLower(c)
			if !seenCols[lower] {
				s.ColumnNames = append(s.ColumnNames, c)
				seenCols[lower] = true
			}
			if fam := families[i]; fam != "" {
				s.TypeFamily[lower] = fam
			}
		}
		vals := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, fmt.Errorf("sample scan for table %q: %w", table, err)
			}
			for i, v := range vals {
				text := sampleText(v)
				if text == "" {
					continue
				}
				lower := strings.ToLower(cols[i])
				s.Columns[lower] = appendUnique(s.Columns[lower], text, 64)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("sample iterate for table %q: %w", table, err)
		}
		rows.Close()
	}
	if len(s.Columns) == 0 {
		return nil, fmt.Errorf("no sample values collected; check --sample-table and table contents")
	}
	return s, nil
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
