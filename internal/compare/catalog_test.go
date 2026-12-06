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
