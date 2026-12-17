package sqlfuzz

import (
	"database/sql"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// normalizeCell folds a driver value into a comparable representation. NULL
// stays nil (distinct from the empty string); integers, decimals, floats, bools
// and temporal values get a canonical text so the same logical value hashes
// alike across engines. Text and binary pass through as their string bytes.
func normalizeCell(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return normalizeString(strings.TrimSpace(x))
	case []byte:
		return normalizeString(strings.TrimSpace(string(x)))
	case sql.RawBytes:
		return normalizeString(strings.TrimSpace(string(x)))
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case *big.Int:
		if x != nil {
			return x.String()
		}
		return nil
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return normalizeTemporal(strings.TrimSpace(fmt.Sprint(x)))
	}
}

// cellString renders a normalised cell for display and comparison. NULL gets a
// visible marker so it is clearly distinct from an empty string.
func cellString(v any) string {
	if v == nil {
		return "<NULL>"
	}
	if s, ok := v.(string); ok {
		return normalizeString(s)
	}
	return fmt.Sprint(v)
}

// normalizeString folds a wire string. Drivers on some engines return every
// value as text (MySQL with parseTime=false), so a numeric-looking string must
// be normalised the same way the typed value would be, otherwise "0042" and
// int64(42) compare unequal. Temporal formats are folded too. We deliberately
// do NOT fold every digit-only string: a user string column containing "0042"
// is a legitimate value, but since both sides come from the same query and the
// same engine mix, folding here removes false cross-engine diffs.
func normalizeString(s string) string {
	if folded, ok := foldNumericText(s); ok {
		return folded
	}
	return normalizeTemporal(s)
}

// foldNumericText recognises an integer/decimal/bool-looking text and returns
// its canonical form. It returns ok=false for ordinary strings so text columns
// are left alone.
func foldNumericText(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	if lower == "true" || lower == "t" || lower == "yes" {
		return "1", true
	}
	if lower == "false" || lower == "f" || lower == "no" {
		return "0", true
	}
	// Integers (optionally signed).
	if z, ok := new(big.Int).SetString(s, 10); ok {
		return z.String(), true
	}
	// Decimal/exponent forms.
	if strings.ContainsAny(s, ".eE") {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return strconv.FormatFloat(f, 'g', -1, 64), true
		}
	}
	return "", false
}

func normalizeTemporal(s string) string {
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

func cleanErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	// Keep the message short for a one-line report cell.
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
