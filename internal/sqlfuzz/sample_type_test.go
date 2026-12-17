package sqlfuzz

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// TestRefineFamilySpansEngines verifies that each supported engine's spelling
// of a type word reaches the same refined family. This is what lets one literal
// fallback table serve MySQL, PostgreSQL, SQL Server and Dameng alike.
func TestRefineFamilySpansEngines(t *testing.T) {
	cases := []struct {
		word string
		want string
	}{
		// integers across engines
		{"INT", "integer"}, {"INTEGER", "integer"}, {"BIGINT", "integer"},
		{"int4", "integer"}, {"INT8", "integer"}, {"UNSIGNED BIGINT", "integer"},
		{"smallint(6)", "integer"}, {"SERIAL", "integer"}, {"BIT", "integer"},
		// year
		{"YEAR", "year"}, {"year(4)", "year"},
		// decimals
		{"DECIMAL", "decimal"}, {"decimal(10,2)", "decimal"},
		{"NUMERIC", "decimal"}, {"DEC", "decimal"}, {"MONEY", "decimal"},
		// floats
		{"FLOAT", "float"}, {"DOUBLE", "float"}, {"double  precision", "float"},
		{"FLOAT8", "float"}, {"REAL", "float"}, {"BINARY_DOUBLE", "float"},
		// bools
		{"BOOL", "bool"}, {"BOOLEAN", "bool"}, {"bool", "bool"},
		// dates / times / timestamps
		{"DATE", "date"}, {"TIME", "time"}, {"TIMETZ", "time"},
		{"DATETIME", "timestamp"}, {"DATETIME2", "timestamp"},
		{"TIMESTAMP", "timestamp"}, {"TIMESTAMPTZ", "timestamp"},
		{"timestamp with time zone", "timestamp"},
		// binary / text
		{"BLOB", "binary"}, {"BYTEA", "binary"}, {"VARBINARY", "binary"},
		{"VARCHAR", "string"}, {"TEXT", "string"}, {"UUID", "string"},
		{"JSON", "string"},
		// unknown falls through to "" (caller uses coarse classifier)
		{"SOMETHING_NEW", ""}, {"", ""},
	}
	for _, tc := range cases {
		if got := refineFamily(tc.word); got != tc.want {
			t.Errorf("refineFamily(%q) = %q, want %q", tc.word, got, tc.want)
		}
	}
}

func TestNormalizeTypeWord(t *testing.T) {
	cases := map[string]string{
		" decimal(10,2) ":             "DECIMAL",
		"UNSIGNED BIGINT":             "BIGINT",
		"double  PRECISION":           "DOUBLE PRECISION",
		"timestamp(6) with time zone": "TIMESTAMP WITH TIME ZONE",
	}
	for in, want := range cases {
		if got := normalizeTypeWord(in); got != want {
			t.Errorf("normalizeTypeWord(%q) = %q, want %q", in, got, want)
		}
	}
}

func generatorForFamily(family string) *Generator {
	s := &Sampler{
		Columns:     map[string][]string{},
		ColumnNames: []string{"c"},
		TypeFamily:  map[string]string{"c": family},
	}
	return NewGenerator(rand.New(rand.NewSource(11)), s)
}

// TestFallbackLiteralByFamily pins the literal shape of every refined family.
// The generated literal must parse on all supported engines.
func TestFallbackLiteralByFamily(t *testing.T) {
	patterns := map[string]*regexp.Regexp{
		"integer":   regexp.MustCompile(`^\d+$`),
		"year":      regexp.MustCompile(`^(19|20)\d{2}$`),
		"decimal":   regexp.MustCompile(`^\d+\.\d+$`),
		"float":     regexp.MustCompile(`^\d+\.\d+$`),
		"bool":      regexp.MustCompile(`^[01]$`),
		"date":      regexp.MustCompile(`^'\d{4}-\d{2}-\d{2}'$`),
		"time":      regexp.MustCompile(`^'\d{2}:\d{2}:\d{2}'$`),
		"timestamp": regexp.MustCompile(`^'\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}'$`),
		"binary":    regexp.MustCompile(`^'[^']*'$`),
		"string":    regexp.MustCompile(`^'[^']*'$`),
	}
	for family, re := range patterns {
		g := generatorForFamily(family)
		for i := 0; i < 40; i++ {
			got := g.fallbackLiteral("c")
			if !re.MatchString(got) {
				t.Errorf("family %q fallbackLiteral = %q, does not match %s", family, got, re)
				break
			}
		}
	}
}

func TestFallbackLiteralDateRangesValid(t *testing.T) {
	g := generatorForFamily("date")
	for i := 0; i < 200; i++ {
		got := strings.Trim(g.fallbackLiteral("c"), "'")
		parts := strings.Split(got, "-")
		if len(parts) != 3 {
			t.Fatalf("bad date %q", got)
		}
		month, day := atoi(parts[1]), atoi(parts[2])
		if month < 1 || month > 12 || day < 1 || day > 28 {
			t.Fatalf("out-of-range date %q", got)
		}
	}
}

func TestAsLiteralNumericFamiliesBare(t *testing.T) {
	for _, family := range []string{"integer", "decimal", "float", "bool", "year"} {
		g := generatorForFamily(family)
		if got := g.asLiteral("c", "42"); got != "42" {
			t.Errorf("family %q asLiteral = %q, want bare 42", family, got)
		}
	}
	for _, family := range []string{"string", "binary", "date", "time", "timestamp"} {
		g := generatorForFamily(family)
		if got := g.asLiteral("c", "o'brien"); got != "'o''brien'" {
			t.Errorf("family %q asLiteral = %q, want quoted+escaped", family, got)
		}
	}
}

func TestFallbackLiteralQualifiedName(t *testing.T) {
	// "user.age" must resolve the "age" family through the trailing segment.
	s := &Sampler{
		Columns:     map[string][]string{},
		ColumnNames: []string{"age"},
		TypeFamily:  map[string]string{"age": "decimal"},
	}
	g := NewGenerator(rand.New(rand.NewSource(5)), s)
	if got := g.fallbackLiteral("user.age"); !strings.Contains(got, ".") {
		t.Errorf("qualified name did not resolve decimal family: %q", got)
	}
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}
