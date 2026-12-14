package compare

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
)

// DataDigest is one side's full-table digest: the row count plus a 256-bit
// multiset fingerprint. Rows is compared first (a count change is always a
// real difference); Digest folds every row's canonical encoding into a single
// order-independent value.
type DataDigest struct {
	Rows   int64
	Digest string // 4 x uint64 in hex (16 chars each), mod 2^61-1 accumulators
}

// DataComparison is the outcome of comparing both sides' data digests. Cols
// lists the shared column names (left-side spelling) that took part, so the
// report can say what was and was not covered.
type DataComparison struct {
	Left  DataDigest
	Right DataDigest
	Same  bool
	Cols  []string
}

// mersenne is 2^61-1. Accumulating row hashes modulo a Mersenne prime keeps
// each limb below 2^61, so the modular add cannot overflow uint64.
const mersenne = uint64(1<<61) - 1

// Digest is an order-independent accumulator. Each row is hashed on its own
// then folded into four limbs. Addition is commutative, so two scans of the
// same rows in different physical orders produce identical digests — this is
// why --data needs no ORDER BY, no shard probe and no primary key: cross-engine
// collation and NULL-ordering differences cannot create a false diff.
// Addition (not XOR) means a row repeated N times contributes N times.
type Digest struct {
	rows int64
	acc  [4]uint64
}

// addRow folds one canonically encoded row into the accumulator.
func (d *Digest) addRow(row []byte) {
	sum := sha256.Sum256(row)
	d.rows++
	for i := 0; i < 4; i++ {
		v := binary.LittleEndian.Uint64(sum[i*8:i*8+8]) % mersenne
		x := d.acc[i] + v // both < 2^61, sum < 2^62 — no overflow
		x = (x & mersenne) + (x >> 61)
		if x >= mersenne {
			x -= mersenne
		}
		d.acc[i] = x
	}
}

// result renders the accumulator into a comparable DataDigest.
func (d *Digest) result() DataDigest {
	var b strings.Builder
	for _, v := range d.acc {
		fmt.Fprintf(&b, "%016x", v)
	}
	return DataDigest{Rows: d.rows, Digest: b.String()}
}

// Cell encoding tags. A distinct tag separates NULL from an integer "1" and
// a text "1"; every payload carries an explicit 4-byte length so no two cells
// can be confused regardless of their bytes.
const (
	tagNull = iota
	tagInt
	tagDecimal
	tagFloat
	tagBool
	tagText
	tagBinary
)

// encodeRow appends one canonically encoded row onto buf (reused across rows)
// and returns the slice. Columns are in a fixed order (the left table's), so
// values and cols line up positionally.
func encodeRow(buf []byte, values []any, cols []Column) []byte {
	buf = buf[:0]
	for i, c := range cols {
		if values[i] == nil {
			buf = append(buf, tagNull)
			buf = appendUint32(buf, 0)
			continue
		}
		tag, payload := encodeCell(values[i], canon(c.Type).Family)
		buf = append(buf, tag)
		buf = appendUint32(buf, uint32(len(payload)))
		buf = append(buf, payload...)
	}
	return buf
}

// encodeCell normalises a driver value by the column's canonical family and
// returns the tag plus its canonical text. Both sides use the left table's
// column definitions, so the tag is identical on both engines even when the
// raw type words differ (int(11) vs integer).
func encodeCell(v any, family string) (byte, string) {
	text := cellText(v)
	switch family {
	case "integer":
		if z, ok := new(big.Int).SetString(text, 10); ok {
			return tagInt, z.String() // "0042" -> "42", "-0" -> "0"
		}
		return tagInt, normalizeDecimal(text)
	case "decimal":
		return tagDecimal, normalizeDecimal(text)
	case "float":
		return tagFloat, normalizeFloat(text)
	case "bool":
		return tagBool, normalizeBool(text)
	case "binary":
		return tagBinary, text
	default:
		// string, json, xml, date/time families and other:* reduce to a
		// canonical string. Temporal values fold to one UTC layout; the rest
		// (JSON, ENUM, SET, ...) pass through because their text is the value.
		return tagText, normalizeTemporal(text)
	}
}

// cellText maps the value a database/driver hands back from Scan into one
// string. MySQL (parseTime=false) returns []byte for everything; pgx returns
// typed values (int64, float64, bool, time.Time, ...); DM/MSSQL differ again.
// Folding them here is what makes the same logical value hash identically
// across engines.
func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case sql.RawBytes:
		return string(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int:
		return strconv.Itoa(x)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case *big.Int:
		if x != nil {
			return x.String()
		}
		return ""
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(x)
	}
}

func appendUint32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// normalizeDecimal folds textual decimals: "1.2300" -> "1.23", "-0.00" ->
// "0", ".5" -> "0.5", "1e3" -> "1000". Engines disagree on trailing zeros and
// scientific notation; the value is what matters, not its spelling.
func normalizeDecimal(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if strings.ContainsAny(s, "eE") {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	parts := strings.SplitN(s, ".", 2)
	ip := strings.TrimLeft(parts[0], "0")
	if ip == "" {
		ip = "0"
	}
	out := ip
	if len(parts) == 2 {
		if fp := strings.TrimRight(parts[1], "0"); fp != "" {
			out += "." + fp
		}
	}
	if neg && out != "0" {
		out = "-" + out
	}
	return out
}

func normalizeFloat(s string) string {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return s
}

func normalizeBool(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "t", "yes", "y":
		return "1"
	case "0", "false", "f", "no", "n":
		return "0"
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// normalizeTemporal parses the common wire formats into one UTC RFC3339Nano
// spelling. A driver that already returned time.Time arrives here as that
// spelling and round-trips unchanged. An unrecognised format is kept verbatim:
// exotic temporal types are not guaranteed byte-identical across engines.
func normalizeTemporal(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"15:04:05.999999999",
		"15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339Nano)
		}
	}
	return s
}

// DigestColumns pairs columns by name case-insensitively (as Compare does),
// keeps only those present on both sides, drops ignored names, and returns the
// shared columns in the left table's ordinal order. An empty set is an error:
// a digest over zero columns could look equal for unrelated tables.
func DigestColumns(left, right Table, ignore []string) ([]Column, error) {
	ignored := make(map[string]bool, len(ignore))
	for _, n := range ignore {
		n = strings.ToLower(strings.TrimSpace(n))
		if n != "" {
			ignored[n] = true
		}
	}
	rightByName := make(map[string]Column, len(right.Cols))
	for _, c := range right.Cols {
		rightByName[strings.ToLower(c.Name)] = c
	}
	var shared []Column
	seen := make(map[string]bool, len(left.Cols))
	for _, c := range left.Cols {
		key := strings.ToLower(c.Name)
		if seen[key] || ignored[key] {
			continue
		}
		if _, ok := rightByName[key]; !ok {
			continue
		}
		seen[key] = true
		shared = append(shared, c)
	}
	if len(shared) == 0 {
		return nil, fmt.Errorf("no shared columns to digest (after --ignore-columns)")
	}
	return shared, nil
}

// dataSelect builds the full-table projection. MySQL and DM scope with the
// schema argument; PG/Gauss and MSSQL use the connection's current
// schema/database (matching the catalogue queries' current_schema() and
// DB_NAME() scoping). Identifiers follow the engine's own quoting rule.
func dataSelect(engine, schema, table string, cols []Column) string {
	e := backend.Normalize(engine)
	be := backend.Must(e)
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, be.QuoteIdent(c.Name))
	}
	from := be.QuoteIdent(table)
	if e == backend.EngineMySQL || e == backend.EngineDM {
		from = be.QuoteIdent(schema) + "." + from
	}
	return "SELECT " + strings.Join(names, ", ") + " FROM " + from
}

// DigestTable scans one table in full and returns its DataDigest. It uses a
// finite read deadline supplied by the caller and logs the SELECT through the
// same db-interaction channel as every other statement.
func DigestTable(ctx context.Context, db *sql.DB, engine, schema, table string, cols []Column) (DataDigest, error) {
	q := dataSelect(engine, schema, table, cols)
	common.LogInteractionSQL(q)
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return DataDigest{}, fmt.Errorf("data digest query failed: %w", err)
	}
	defer rows.Close()

	values := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	d := &Digest{}
	buf := make([]byte, 0, 512)
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return DataDigest{}, fmt.Errorf("data digest scan failed: %w", err)
		}
		buf = encodeRow(buf, values, cols)
		d.addRow(buf)
	}
	if err := rows.Err(); err != nil {
		return DataDigest{}, fmt.Errorf("data digest iteration failed: %w", err)
	}
	return d.result(), nil
}

// CompareData judges two digests. A row-count change or a fingerprint change
// is a real difference (same weight as a structural "diff"); identical counts
// and fingerprints mean the full-table comparison passed.
func CompareData(left, right DataDigest) DataComparison {
	return DataComparison{
		Left:  left,
		Right: right,
		Same:  left.Rows == right.Rows && left.Digest == right.Digest,
	}
}
