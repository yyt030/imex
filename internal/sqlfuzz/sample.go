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

// familyList maps a row's column types to canonical family words using the
// backend's metadata classifier. Unknown types yield an empty family, which
// the generator treats as "string" for literal fallback.
func familyList(be backend.Backend, cts []*sql.ColumnType) []string {
	families := make([]string, len(cts))
	for i, ct := range cts {
		if ct == nil {
			continue
		}
		families[i] = kindFamily(be.MetadataKind(ct.DatabaseTypeName()))
	}
	return families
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

// SaveSampler writes a sampler snapshot as JSON so gen can run fully offline:
// a fixed sample file makes generation byte-for-byte reproducible without a DB.
func SaveSampler(path string, s *Sampler) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0644)
}

// LoadSampler reads a sampler snapshot written by SaveSampler.
func LoadSampler(path string) (*Sampler, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Sampler
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("sample file %s: %w", path, err)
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
