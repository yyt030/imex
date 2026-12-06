package list

import (
	"strings"
	"testing"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/config"
)

// countSelectColumns counts the top-level comma-separated items between SELECT
// and FROM, ignoring commas nested inside parentheses (COALESCE, subqueries and
// function calls all carry commas that are not column separators).
func countSelectColumns(q string) int {
	// Walk the string once, tracking paren depth. Only accept SELECT as the
	// outer projection start and FROM as its end when depth is zero, so a
	// scalar subquery's own SELECT/FROM does not end the scan. FROM is matched
	// as a whole word surrounded by whitespace, so newline-separated FROM (as
	// in the MSSQL statement) is recognised too.
	upper := strings.ToUpper(q)
	start, from := -1, -1
	depth := 0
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
	body := q[start:from]
	depth = 0
	n := 1
	for _, ch := range body {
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

// TestColumnsQueryShapeAcrossEngines pins the real risk of adding two columns:
// every engine's SELECT must yield exactly as many columns as its declared
// columns slice, otherwise list.go allocates the wrong number of scan targets
// and every row is misaligned. It also pins that charset/collation are the last
// two columns on all five engines.
func TestColumnsQueryShapeAcrossEngines(t *testing.T) {
	cases := []struct {
		engine string
		cfg    *config.ListConfig
	}{
		{string(backend.EngineMySQL), listCfg(ObjectColumns)},
		{string(backend.EnginePG), pgListCfg(ObjectColumns)},
		{string(backend.EngineGauss), config.NewListConfig()},
		{string(backend.EngineDM), dmListCfg(ObjectColumns)},
		{string(backend.EngineMSSQL), config.NewListConfig()},
	}
	for _, tc := range cases {
		t.Run(tc.engine, func(t *testing.T) {
			c := tc.cfg
			c.Engine = tc.engine
			c.Object = ObjectColumns
			c.Database = "mydb"
			c.Table = "users"
			q, _, cols, err := BuildQuery(c)
			if err != nil {
				t.Fatalf("BuildQuery: %v", err)
			}
			if got := countSelectColumns(q); got != len(cols) {
				t.Errorf("SELECT has %d columns but columns slice has %d: %s", got, len(cols), q)
			}
			if len(cols) < 2 || cols[len(cols)-2] != "charset" || cols[len(cols)-1] != "collation" {
				t.Errorf("last two columns are %v, want charset,collation", cols[len(cols)-2:])
			}
		})
	}
}
