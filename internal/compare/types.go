package compare

import (
	"strings"

	"github.com/imex/internal/backend"
)

// canonType reduces an engine's raw type word to a comparable canonical form.
// Family is the broad class, Sub is the specific type within it (so int and
// bigint stay distinct), and Width carries the declared length/precision.
// This lets "int(11)" and "integer" be the same concept (Word) while
// "int(11)" and "bigint", or "varchar(32)" and "varchar(64)", stay Diff.
//
// It is intentionally not a server-side type: no engine exposes a single
// portable name, so this is the tool's own smallest common vocabulary.
type canonType struct {
	Family string
	Sub    string
	Width  string
}

// synonyms maps an engine's multi-word or alternate spelling to one sub-type
// name. Applied before whitespace is stripped, so "character varying" is not
// mistaken for "char".
var synonyms = map[string]string{
	"integer":                     "int",
	"int4":                        "int",
	"int8":                        "bigint",
	"int2":                        "smallint",
	"numeric":                     "decimal",
	"dec":                         "decimal",
	"character varying":           "varchar",
	"character":                   "char",
	"double precision":            "double",
	"float8":                      "double",
	"float4":                      "real",
	"bool":                        "boolean",
	"timestamp without time zone": "timestamp",
	"timestamp with time zone":    "timestamptz",
	"time without time zone":      "time",
	"time with time zone":         "timetz",
	"long raw":                    "longraw",
}

func canon(raw string) canonType {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, " unsigned")
	s = strings.TrimSuffix(s, " zerofill")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}

	word, args := s, ""
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		word = s[:i]
		args = s[i+1 : len(s)-1]
	}
	args = strings.ReplaceAll(args, " ", "")

	sub := word
	if mapped, ok := synonyms[word]; ok {
		sub = mapped
	}
	// DM's NUMBER(p,s) with a non-zero scale is a decimal; without one it is
	// an integer. Fold the sub-type the same way the family is folded so
	// NUMBER(10,2) and decimal(10,2) compare as the same concept.
	if sub == "number" {
		if scale := tuple(args, 1); scale != "" && scale != "0" {
			sub = "decimal"
		}
	}
	family := familyOf(sub, args)
	return canonType{Family: family, Sub: sub, Width: widthOf(family, args, sub)}
}

// familyOf maps a normalised sub-type word to its broad family. Unknown words
// fall to "other:<word>" and compare by exact spelling, so an unrecognised
// type never silently compares equal.
func familyOf(word, args string) string {
	switch word {
	case "tinyint", "smallint", "mediumint", "int", "bigint", "serial", "bigserial", "smallserial", "number":
		if word == "number" {
			if scale := tuple(args, 1); scale != "" && scale != "0" {
				return "decimal"
			}
			return "integer"
		}
		return "integer"
	case "decimal", "money", "smallmoney":
		return "decimal"
	case "float", "real", "double", "binary_float", "binary_double":
		return "float"
	case "char", "nchar", "varchar", "nvarchar", "varchar2", "nvarchar2",
		"text", "ntext", "clob", "nclob", "longtext", "mediumtext", "tinytext", "sysname", "longraw":
		return "string"
	case "binary", "varbinary", "blob", "tinyblob", "mediumblob", "longblob", "bytea", "raw", "image", "uniqueidentifier":
		return "binary"
	case "bit":
		if args != "" && args != "1" {
			return "binary"
		}
		return "bool"
	case "boolean":
		return "bool"
	case "date":
		return "date"
	case "time", "timetz":
		return "time"
	case "datetime", "smalldatetime", "datetime2":
		return "datetime"
	case "timestamp", "timestamptz":
		return "timestamp"
	case "year":
		return "year"
	case "json", "jsonb":
		return "json"
	case "xml":
		return "xml"
	default:
		return "other:" + word
	}
}

// widthOf returns the meaningful width tuple. Display widths on integer types
// are ignored; width on strings, precision/scale on decimals, fractional-second
// precision on date-times and the member list on ENUM/SET are kept.
//
// ENUM/SET deserve special care: canon folds their family to other:enum /
// other:set and their sub to the bare word, so without carrying args into Width
// two enums with different members would compare equal in family/sub/width and
// be graded merely Word by the raw-spelling fallback. The member list is part
// of the type's meaning — adding, removing or reordering a member changes both
// the accepted values and their ordinal encoding — so it must be a real Diff.
// Likewise DATETIME(3) against DATETIME(6) changes the stored precision and is
// a real Diff, not a spelling variant.
func widthOf(family, args, sub string) string {
	switch family {
	case "string", "binary":
		if args == "" {
			return ""
		}
		if strings.EqualFold(args, "max") {
			return "max"
		}
		return args
	case "decimal", "float", "datetime", "timestamp", "time", "timetz":
		return args
	case "other:enum", "other:set":
		return args
	default:
		return ""
	}
}

func tuple(s string, i int) string {
	parts := strings.Split(s, ",")
	if i >= len(parts) {
		return ""
	}
	return strings.TrimSpace(parts[i])
}

// nullableLevel compares two engines' nullability spellings. YES/Y/1/true and
// their negatives are folded to a boolean first; if both are the same concept
// but spelled differently the answer is Word.
func nullableLevel(a, b string) Level {
	va, oka := nullBool(a)
	vb, okb := nullBool(b)
	if oka && okb {
		if va == vb {
			return Same
		}
		return Diff
	}
	return wordOrDiff(a, b)
}

func nullBool(s string) (bool, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "YES", "Y", "1", "TRUE":
		return true, true
	case "NO", "N", "0", "FALSE":
		return false, true
	default:
		return false, false
	}
}

// wordOrDiff is the strict-equality primitive: equal strings are Same, and
// everything else is Diff. Engine-specific synonyms are folded by the caller
// (canon / nullableLevel) before reaching here; what remains is a real
// difference or a spelling the tool cannot normalise.
func wordOrDiff(a, b string) Level {
	if a == b {
		return Same
	}
	return Diff
}

// typeLevel compares two columns' declared types. Family, sub-type and width
// must all agree. When they do, an identical raw spelling is Same and a
// different cross-engine spelling (integer vs int(11), NUMBER(10,2) vs
// decimal(10,2)) is Word. A different sub-type (int vs bigint) or width is Diff.
func typeLevel(a, b Column) Level {
	ca, cb := canon(a.Type), canon(b.Type)
	if !sameFamily(ca, cb) || !sameSub(ca, cb) || ca.Width != cb.Width {
		return Diff
	}
	if strings.EqualFold(strings.TrimSpace(a.Type), strings.TrimSpace(b.Type)) {
		return Same
	}
	return Word
}

// sameFamily folds the few pairs the engines spell as different words but mean
// the same thing: MySQL DATETIME is PostgreSQL's timestamp without time zone,
// and both are plain wall-clock date-times. Keeping the pair distinct above
// would flag every otherwise-identical cross-engine table as a real diff.
func sameFamily(a, b canonType) bool {
	if a.Family == b.Family {
		return true
	}
	pair := func(x, y string) bool {
		return (a.Family == x && b.Family == y) || (a.Family == y && b.Family == x)
	}
	return pair("datetime", "timestamp")
}

// sameSub mirrors sameFamily for the sub-type: DATETIME and (without time
// zone) TIMESTAMP are the same wall-clock concept, so their sub-types are
// treated as equal and the raw spelling difference is graded Word.
func sameSub(a, b canonType) bool {
	if a.Sub == b.Sub {
		return true
	}
	pair := func(x, y string) bool {
		return (a.Sub == x && b.Sub == y) || (a.Sub == y && b.Sub == x)
	}
	return pair("datetime", "timestamp")
}

// defaultLevel compares two DEFAULT expressions. Literal text is compared
// strictly; the engine's own spelling of an empty default ("NULL" against "")
// is treated as Word.
func defaultLevel(a, b string) Level {
	na, nb := strings.TrimSpace(a), strings.TrimSpace(b)
	if na == nb {
		return Same
	}
	if (na == "" || strings.EqualFold(na, "null")) && (nb == "" || strings.EqualFold(nb, "null")) {
		return Word
	}
	return Diff
}

// keyLevel compares the column KEY flag. MySQL spells PRI/UNI/MUL while PG
// spells PRI/UNI and DM/MSSQL report nothing; an absent flag is a Word
// difference (the key still shows up in the index list), not a real one.
func keyLevel(a, b string) Level {
	na, nb := strings.ToUpper(strings.TrimSpace(a)), strings.ToUpper(strings.TrimSpace(b))
	if na == nb {
		return Same
	}
	if na == "" || nb == "" {
		return Word
	}
	return Diff
}

// charsetAliases folds a handful of names that are genuinely the same encoding
// onto one canonical spelling. MySQL spells full UTF-8 "utf8mb4" while PG/Gauss
// spell it "UTF8"; both cover the same 1-4 byte range, so treating them as a
// real Diff made every cross-engine varchar column look structurally broken.
// Deliberately absent: "utf8"/"utf8mb3" (3-byte cap -- a real difference from
// utf8mb4), and every collation name (utf8mb4_bin vs utf8mb4_general_ci are
// different ordering rules and must stay Diff).
var charsetAliases = map[string]string{
	"UTF8MB4": "UTF8",
}

func canonCharset(s string) string {
	n := strings.ToUpper(strings.TrimSpace(s))
	if folded, ok := charsetAliases[n]; ok {
		return folded
	}
	return n
}

// charsetLevel compares a column's charset or collation name. The names are
// identifiers and case-insensitive on every engine that reports them, so they
// are upper-cased (and alias-folded, see charsetAliases) before comparison. An
// empty value means the engine reports nothing for this column -- DM reports
// neither, MSSQL has no column charset, and MySQL/PG leave collation empty for
// non-character columns -- so a blank against a value is a Word difference
// (same engine vocabulary gap as keyLevel), not a real one. Two non-empty but
// different names are a real Diff: they change how values are stored and
// ordered even when the declared type is identical.
func charsetLevel(a, b string) Level {
	na, nb := canonCharset(a), canonCharset(b)
	if na == nb {
		return Same
	}
	if na == "" || nb == "" {
		return Word
	}
	return Diff
}

// extraLevel compares identity/generated markers. auto_increment (MySQL) and
// an identity column (PG/MSSQL) are the same concept; a bare empty extra on
// the other side is a Word difference.
func extraLevel(a, b string) Level {
	na, nb := strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if na == nb {
		return Same
	}
	isIdentity := func(s string) bool {
		return strings.Contains(s, "auto_increment") || strings.Contains(s, "identity")
	}
	if isIdentity(na) && isIdentity(nb) {
		return Word
	}
	if na == "" || nb == "" {
		return Word
	}
	return Diff
}

// tableAttrLevel compares a table-level attribute (charset or collation) with
// an explicit cross-engine rule. Unlike the column attributes these are
// engine-scoped properties, so a value-vs-value difference means different
// things depending on whether the two sides are the same engine:
//
//   - equal (after alias folding) is Same;
//   - a blank on either side is a vocabulary gap (Word), the same rule the
//     column charset/key levels use for an engine that reports nothing;
//   - two different values on the SAME engine are a real Diff;
//   - two different values on DIFFERENT engines are a Word: the two engines
//     simply name or scope the property differently (MySQL's table-level
//     utf8mb4 against PG's database-level UTF8, a heap access method against
//     InnoDB). Grading these Diff would make every cross-engine compare report
//     a structural failure that --fail-on-diff could not ignore.
//
// This is the one place where engine identity is allowed to soften a level;
// column and index comparison stay engine-agnostic.
func tableAttrLevel(a, b, engineA, engineB string) Level {
	na, nb := canonCharset(a), canonCharset(b)
	if na == nb {
		return Same
	}
	if na == "" || nb == "" {
		return Word
	}
	if normaliseEngine(engineA) != normaliseEngine(engineB) {
		return Word
	}
	return Diff
}

// commentLevel compares table comments strictly as text: comments are
// operator-authored and portable across engines, so two different non-empty
// comments are a real Diff even cross-engine. Only a blank on one side is a
// Word (the engine reports none, or no comment was set), matching the report's
// vocabulary-gap rule for other attributes.
func commentLevel(a, b string) Level {
	na, nb := strings.TrimSpace(a), strings.TrimSpace(b)
	if na == nb {
		return Same
	}
	if na == "" || nb == "" {
		return Word
	}
	return Diff
}

// normaliseEngine resolves an engine alias exactly as cmd does, so a config
// carrying "PG" and one carrying "pg" are told they are on the same engine.
func normaliseEngine(s string) string {
	e, err := backend.Parse(s)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(s))
	}
	return string(e)
}
