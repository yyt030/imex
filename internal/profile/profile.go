// Package profile computes a data profile of one table: per-column null rate,
// distinct count, min/max and length extremes, plus encoding sentinels (U+FFFD,
// NUL bytes, invalid UTF-8) that surface the silent corruption a migration can
// introduce. Two profiles taken before and after a migration are compared by
// CompareProfiles to catch truncation, precision loss and mojibake early —
// cheaper and more diagnostic than a full row-by-row digest diff.
package profile

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
)

// ColumnKind is the coarse family a column's statistics are computed for.
// It is derived from the driver's DatabaseTypeName via the backend classifier,
// with a numeric refinement so DECIMAL/FLOAT get numeric min/max.
type StatKind string

const (
	StatNumber StatKind = "number"
	StatText   StatKind = "text"
	StatBinary StatKind = "binary"
	StatOther  StatKind = "other"
)

// ColumnProfile is the statistics of one column.
type ColumnProfile struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`                      // driver DatabaseTypeName, verbatim
	Kind      StatKind `json:"kind"`                      // family used for min/max and length
	Count     int64    `json:"count"`                     // non-null values seen
	Nulls     int64    `json:"nulls"`                     // NULL values seen
	Distinct  int64    `json:"distinct"`                  // distinct non-null values (capped)
	Min       string   `json:"min,omitempty"`             // smallest value (numeric or lexical)
	Max       string   `json:"max,omitempty"`             // largest value
	MaxLen    int64    `json:"max_len,omitempty"`         // max byte length (text/binary)
	Truncated bool     `json:"distinct_capped,omitempty"` // distinct hit the cap
	// Encoding sentinels (text/binary columns).
	ReplacementChar int64 `json:"u_fffd,omitempty"` // U+FFFD replacement char
	NULBytes        int64 `json:"nul_bytes,omitempty"`
	InvalidUTF8     int64 `json:"invalid_utf8,omitempty"`
}

// Profile is one table's profile. Rows is the total row count scanned.
type Profile struct {
	Engine      string          `json:"engine"`
	Table       string          `json:"table"`
	Schema      string          `json:"schema,omitempty"`
	Rows        int64           `json:"rows"`
	Columns     []ColumnProfile `json:"columns"`
	DistinctCap int             `json:"distinct_cap,omitempty"`
}

// Options controls one profile capture.
type Options struct {
	Engine      string
	Schema      string
	Table       string
	DistinctCap int // max distinct values tracked per column (0 = default 10000)
	SampleRows  int // 0 = all rows; >0 scans at most this many rows
}

// Collector accumulates statistics for all columns of one scan.
type Collector struct {
	prof   *Profile
	kinds  []StatKind
	seen   []map[string]bool
	capped []bool
	capN   int
}

// NewCollector prepares collectors for the columns described by cts.
func NewCollector(engine string, schema, table string, columns []string, cts []*sql.ColumnType, opts Options) *Collector {
	be := backend.Must(backend.Normalize(engine))
	capN := opts.DistinctCap
	if capN <= 0 {
		capN = 10000
	}
	prof := &Profile{
		Engine: string(be.Engine()), Schema: schema, Table: table,
		Columns: make([]ColumnProfile, len(columns)), DistinctCap: capN,
	}
	c := &Collector{prof: prof, kinds: make([]StatKind, len(columns)),
		seen: make([]map[string]bool, len(columns)), capped: make([]bool, len(columns)), capN: capN}
	for i, name := range columns {
		typeName := ""
		kind := StatOther
		if i < len(cts) && cts[i] != nil {
			typeName = cts[i].DatabaseTypeName()
			kind = statKind(be, typeName)
		}
		prof.Columns[i] = ColumnProfile{Name: name, Type: typeName, Kind: kind}
		c.kinds[i] = kind
		c.seen[i] = map[string]bool{}
	}
	return c
}

// statKind derives a statistics family from the driver type word.
func statKind(be backend.Backend, typeName string) StatKind {
	if be.MetadataBinary(typeName) {
		return StatBinary
	}
	switch be.MetadataKind(typeName) {
	case common.KindNumber, common.KindYear:
		return StatNumber
	}
	up := strings.ToUpper(strings.TrimSpace(typeName))
	if up == "BOOL" || up == "BOOLEAN" {
		return StatNumber // 0/1
	}
	// Text and date/time families are compared lexically; char/set/json included.
	switch up {
	case "CHAR", "VARCHAR", "VARCHAR2", "NCHAR", "NVARCHAR", "TEXT", "TINYTEXT",
		"MEDIUMTEXT", "LONGTEXT", "CLOB", "NCLOB", "ENUM", "SET", "JSON", "XML", "UUID":
		return StatText
	}
	return StatOther
}

// AddRow folds one scanned row (values as text; nil for NULL) into the profile.
func (c *Collector) AddRow(vals []any) {
	c.prof.Rows++
	for i, v := range vals {
		cp := &c.prof.Columns[i]
		if v == nil {
			cp.Nulls++
			continue
		}
		text := cellText(v)
		cp.Count++
		// Distinct with a cap: once capped, stop growing the set but keep counting
		// only up to the cap (an exact count past the cap is not claimed).
		if !c.capped[i] {
			c.seen[i][text] = true
			if len(c.seen[i]) >= c.capN {
				c.capped[i] = true
				cp.Truncated = true
			}
		}
		cp.Distinct = int64(len(c.seen[i]))
		// min/max, type-aware.
		if cp.Count == 1 {
			cp.Min, cp.Max = text, text
		} else if less(text, cp.Min, c.kinds[i]) {
			cp.Min = text
		} else if less(cp.Max, text, c.kinds[i]) {
			cp.Max = text
		}
		// Length and encoding sentinels.
		if c.kinds[i] == StatText || c.kinds[i] == StatBinary || c.kinds[i] == StatOther {
			if l := int64(len(text)); l > cp.MaxLen {
				cp.MaxLen = l
			}
		}
		if strings.ContainsRune(text, utf8.RuneError) && !utf8.ValidString(text) {
			cp.InvalidUTF8++
		} else {
			if strings.ContainsRune(text, '\uFFFD') {
				cp.ReplacementChar++
			}
		}
		if strings.IndexByte(text, 0) >= 0 {
			cp.NULBytes++
		}
	}
}

func (c *Collector) Result() *Profile {
	// Distinct is exact when not capped, otherwise report the cap with a flag.
	for i := range c.prof.Columns {
		if c.capped[i] {
			c.prof.Columns[i].Distinct = int64(c.capN)
		}
	}
	return c.prof
}

// Collect scans opts.Table and returns its profile.
func Collect(ctx context.Context, db *sql.DB, opts Options) (*Profile, error) {
	be := backend.Must(backend.Normalize(opts.Engine))
	name := be.QuoteIdent(opts.Table)
	if opts.Schema != "" {
		name = be.QuoteIdent(opts.Schema) + "." + name
	}
	q := "SELECT * FROM " + name
	if opts.SampleRows > 0 {
		q += fmt.Sprintf(" LIMIT %d", opts.SampleRows)
	}
	common.LogInteractionSQL(q)
	rows, err := db.QueryContext(ctx, common.TagSQL(q))
	if err != nil {
		return nil, errors.Wrapf(err, "profile query for %s failed", opts.Table)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, errors.Wrap(err, "profile columns failed")
	}
	cts, _ := rows.ColumnTypes()
	c := NewCollector(opts.Engine, opts.Schema, opts.Table, cols, cts, opts)
	raw := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, errors.Wrap(err, "profile scan failed")
		}
		vals := make([]any, len(raw))
		copy(vals, raw)
		c.AddRow(vals)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "profile iterate failed")
	}
	return c.Result(), nil
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	default:
		return fmt.Sprint(x)
	}
}

// less compares a<b for min/max, numerically for StatNumber and lexically
// otherwise. Non-numeric text in a numeric column falls back to lexical so a
// mixed column never panics or silently drops values.
func less(a, b string, kind StatKind) bool {
	if kind == StatNumber {
		af, aerr := strconv.ParseFloat(a, 64)
		bf, berr := strconv.ParseFloat(b, 64)
		if aerr == nil && berr == nil {
			if math.IsNaN(af) || math.IsNaN(bf) {
				return a < b
			}
			return af < bf
		}
	}
	return a < b
}

// Write serialises one profile as a single JSON object line (JSONL, one profile
// per line). Multiple tables append lines.
func Write(w io.Writer, p *Profile) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	_, err = w.Write([]byte("\n"))
	return err
}

// Read loads a profile JSONL file (one profile per line).
func Read(path string) ([]*Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var out []*Profile
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var p Profile
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			return nil, errors.Wrapf(err, "profile %s line %d", path, lineNo)
		}
		out = append(out, &p)
	}
	if err := sc.Err(); err != nil {
		return nil, errors.Wrapf(err, "reading profile %s", path)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Table < out[j].Table })
	return out, nil
}
