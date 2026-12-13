package compare

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/imex/internal/backend"
)

func textNull(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func TestColumnQueryAllEngines(t *testing.T) {
	engines := []string{
		string(backend.EngineMySQL), string(backend.EnginePG),
		string(backend.EngineGauss), string(backend.EngineDM),
		string(backend.EngineMSSQL),
	}
	for _, e := range engines {
		q, args, scan, err := columnQuery(e, "db", "tbl")
		if err != nil {
			t.Errorf("%s columnQuery: %v", e, err)
			continue
		}
		if q == "" || scan == nil {
			t.Errorf("%s columnQuery returned empty query or scanner", e)
		}
		if strings.Contains(strings.ToLower(q), "select *") {
			t.Errorf("%s columnQuery selects * (should name columns)", e)
		}
		if len(args) != 2 {
			t.Errorf("%s columnQuery args = %d, want 2", e, len(args))
		}
		iq, iargs, iscan, err := indexQuery(e, "db", "tbl")
		if err != nil {
			t.Errorf("%s indexQuery: %v", e, err)
			continue
		}
		if iq == "" || iscan == nil || len(iargs) < 1 {
			t.Errorf("%s indexQuery incomplete: q=%q args=%d scan=%v", e, iq, len(iargs), iscan != nil)
		}
	}
}

// countSelectColumns counts the top-level comma-separated items between the
// outer SELECT and its matching FROM, ignoring commas nested in parentheses
// (COALESCE, CASE and PG's charset subquery all carry such commas). Mirrors the
// helper in internal/list so the two packages pin the same query-shape rule.
func countSelectColumns(q string) int {
	upper := strings.ToUpper(q)
	start, from, depth := -1, -1, 0
	for i := 0; i < len(q); i++ {
		switch upper[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth != 0 {
			continue
		}
		if start < 0 && strings.HasPrefix(upper[i:], "SELECT ") {
			start = i + len("SELECT ")
			i = start - 1
			continue
		}
		if start >= 0 && from < 0 && i > start && upper[i] == 'F' &&
			(i == 0 || q[i-1] == ' ' || q[i-1] == '\n' || q[i-1] == '\t') &&
			strings.HasPrefix(upper[i:], "FROM ") {
			from = i
			break
		}
	}
	if start < 0 {
		return 0
	}
	if from < 0 {
		from = len(q)
	}
	depth, n := 0, 1
	for _, ch := range q[start:from] {
		switch ch {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				n++
			}
		}
	}
	return n
}

// TestColumnQueryCharsetCollation pins the two new columns on all five
// engines: the SELECT must contain exactly as many columns as the scanner
// reads, charset/collation must be the last two, and the scanner must pull the
// value at that index into the Column (not an adjacent one).
func TestColumnQueryCharsetCollation(t *testing.T) {
	cases := []struct {
		engine       string
		wantCols     int
		charsetIdx   int
		collationIdx int
	}{
		{string(backend.EngineMySQL), 10, 8, 9},
		{string(backend.EnginePG), 13, 11, 12},
		{string(backend.EngineGauss), 13, 11, 12},
		{string(backend.EngineDM), 13, 11, 12},
		{string(backend.EngineMSSQL), 13, 11, 12},
	}
	for _, tc := range cases {
		t.Run(tc.engine, func(t *testing.T) {
			q, _, scan, err := columnQuery(tc.engine, "db", "tbl")
			if err != nil {
				t.Fatalf("columnQuery: %v", err)
			}
			if got := countSelectColumns(q); got != tc.wantCols {
				t.Errorf("SELECT has %d columns, want %d: %s", got, tc.wantCols, q)
			}
			for _, fragment := range []string{"CHARACTER_SET_NAME", "COLLATION_NAME"} {
				if tc.engine == string(backend.EngineMySQL) {
					if !strings.Contains(strings.ToUpper(q), fragment) {
						t.Errorf("query missing %s", fragment)
					}
				}
			}
			// Build a row of the right width with distinct markers at the
			// charset/collation indices; the scanner must map them correctly.
			r := make(row, tc.wantCols)
			for i := range r {
				r[i] = textNull("v")
			}
			r[tc.charsetIdx] = textNull("utf8mb4")
			r[tc.collationIdx] = textNull("utf8mb4_bin")
			col, err := scan(r)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			if col.Charset != "utf8mb4" || col.Collation != "utf8mb4_bin" {
				t.Errorf("scanned charset/collation = %q/%q, want utf8mb4/utf8mb4_bin", col.Charset, col.Collation)
			}
		})
	}
}

// TestPGCharsetOnlyForCharacterColumns pins the fix for cross-engine charset
// noise: the database encoding must be reported only for character columns,
// not stamped onto every int/decimal column where MySQL reports NULL.
func TestPGCharsetOnlyForCharacterColumns(t *testing.T) {
	for _, e := range []string{string(backend.EnginePG), string(backend.EngineGauss)} {
		q, _, _, err := columnQuery(e, "db", "tbl")
		if err != nil {
			t.Fatalf("%s columnQuery: %v", e, err)
		}
		if !strings.Contains(q, "c.data_type IN ('character varying', 'character', 'text', 'citext', 'name')") {
			t.Errorf("%s charset not scoped to character columns: %s", e, q)
		}
		if !strings.Contains(q, "ELSE '' END") {
			t.Errorf("%s charset has no empty fallback for non-character columns", e)
		}
	}
}

func TestQuestionToDollar(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"WHERE a = ? AND b = ?", "WHERE a = $1 AND b = $2"},
		{"WHERE x = ?", "WHERE x = $1"},
		{"no placeholder", "no placeholder"},
	}
	for _, tc := range cases {
		if got := questionToDollar(tc.in); got != tc.want {
			t.Errorf("questionToDollar(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestTableAttrQueryAllEngines pins the table-level attribute statement on all
// five engines: it must project three columns, carry the right arg count and
// reject an unsupported engine. The scanner must map (charset, collation,
// comment) to the right fields.
func TestTableAttrQueryAllEngines(t *testing.T) {
	cases := []struct {
		engine  string
		wantArg int
	}{
		{string(backend.EngineMySQL), 2},
		{string(backend.EnginePG), 1},
		{string(backend.EngineGauss), 1},
		{string(backend.EngineDM), 2},
		{string(backend.EngineMSSQL), 2},
	}
	for _, tc := range cases {
		t.Run(tc.engine, func(t *testing.T) {
			q, args, err := tableAttrQuery(tc.engine, "db", "tbl")
			if err != nil {
				t.Fatalf("tableAttrQuery: %v", err)
			}
			if q == "" {
				t.Fatal("empty query")
			}
			if strings.Contains(strings.ToUpper(q), "SELECT *") {
				t.Errorf("query selects *: %s", q)
			}
			if len(args) != tc.wantArg {
				t.Errorf("args = %d, want %d: %s", len(args), tc.wantArg, q)
			}
			// The uniform scanner reads exactly three columns.
			if got := countSelectColumns(q); got != 3 {
				t.Errorf("SELECT has %d columns, want 3: %s", got, q)
			}
			a := scanTableAttrs(row{textNull("utf8mb4"), textNull("utf8mb4_bin"), textNull("hello")})
			if a.Charset != "utf8mb4" || a.Collation != "utf8mb4_bin" || a.Comment != "hello" {
				t.Errorf("scanTableAttrs = %+v", a)
			}
		})
	}
}

func TestTableAttrQueryUnsupportedEngine(t *testing.T) {
	if _, _, err := tableAttrQuery("oracle", "db", "t"); err == nil {
		t.Error("expected error for unsupported engine")
	}
}

func TestUnsupportedEngine(t *testing.T) {
	if _, _, _, err := columnQuery("oracle", "db", "t"); err == nil {
		t.Error("expected error for unsupported engine")
	}
	if _, _, _, err := indexQuery("oracle", "db", "t"); err == nil {
		t.Error("expected error for unsupported engine")
	}
}

func TestIndexGroupScanner(t *testing.T) {
	s := indexGroupScanner(0, 1, 2, 3)
	r1 := row{textNull("idx"), textNull("0"), textNull("1"), textNull("a")}
	r2 := row{textNull("idx"), textNull("0"), textNull("2"), textNull("b")}
	i1, _ := s(r1)
	i2, _ := s(r2)
	if i1.Name != "idx" || i1.NonUnique != "0" {
		t.Errorf("unexpected first index: %+v", i1)
	}
	if len(i1.Cols) != 1 || i1.Cols[0].Column != "a" {
		t.Errorf("unexpected first cols: %+v", i1.Cols)
	}
	if len(i2.Cols) != 1 || i2.Cols[0].Column != "b" {
		t.Errorf("unexpected second cols: %+v", i2.Cols)
	}
}
