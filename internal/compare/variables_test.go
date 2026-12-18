package compare

import (
	"bytes"
	"strings"
	"testing"
)

func TestVariablesQuery(t *testing.T) {
	cases := []struct {
		engine string
		want   string
	}{
		{"mysql", "SHOW GLOBAL VARIABLES"},
		{" MYSQL ", "SHOW GLOBAL VARIABLES"},
		{"pg", "SELECT name, setting FROM pg_settings"},
		{" PG ", "SELECT name, setting FROM pg_settings"},
		{"gauss", "SELECT name, setting FROM pg_settings"},
		{"gaussdb", "SELECT name, setting FROM pg_settings"},
		{"dm", "SELECT name, value FROM v$parameter"},
		{"dameng", "SELECT name, value FROM v$parameter"},
		{"mssql", "SELECT name, CAST(value_in_use AS NVARCHAR(4000)) FROM sys.configurations"},
	}
	for _, c := range cases {
		got, err := VariablesQuery(c.engine)
		if err != nil {
			t.Errorf("VariablesQuery(%q): %v", c.engine, err)
			continue
		}
		if got != c.want {
			t.Errorf("VariablesQuery(%q) = %q, want %q", c.engine, got, c.want)
		}
	}
	if _, err := VariablesQuery("nosuchdb"); err == nil {
		t.Error("VariablesQuery(nosuchdb) should error")
	}
}

func TestCompareVariables(t *testing.T) {
	left := []Variable{
		{Name: "a", Value: "1"},
		{Name: "b", Value: "2"},
		{Name: "c", Value: "3"},
	}
	right := []Variable{
		{Name: "a", Value: "1"},  // same
		{Name: "b", Value: "99"}, // value diff
		{Name: "d", Value: "4"},  // right only
	}
	c := CompareVariables(left, right)
	if c.Same {
		t.Error("expected Same=false")
	}
	if c.Counts.Same != 1 || c.Counts.ValueDiff != 1 || c.Counts.LeftOnly != 1 || c.Counts.RightOnly != 1 {
		t.Errorf("counts = %+v", c.Counts)
	}
	wantFields := []VariableField{
		{Kind: "value", Name: "b", Left: "2", Right: "99"},
		{Kind: "left-only", Name: "c", Left: "3"},
		{Kind: "right-only", Name: "d", Right: "4"},
	}
	if len(c.Fields) != len(wantFields) {
		t.Fatalf("fields = %d, want %d: %+v", len(c.Fields), len(wantFields), c.Fields)
	}
	for i, w := range wantFields {
		if c.Fields[i] != w {
			t.Errorf("fields[%d] = %+v, want %+v", i, c.Fields[i], w)
		}
	}
	if len(c.SameFields) != 1 || c.SameFields[0].Name != "a" {
		t.Errorf("same fields = %+v", c.SameFields)
	}
}

func TestCompareVariablesIdentical(t *testing.T) {
	v := []Variable{{Name: "x", Value: "1"}, {Name: "y", Value: "2"}}
	c := CompareVariables(v, v)
	if !c.Same {
		t.Error("identical inventories must be Same")
	}
	if len(c.Fields) != 0 {
		t.Errorf("identical inventories have %d diff fields", len(c.Fields))
	}
	if c.Counts.Same != 2 {
		t.Errorf("same count = %d, want 2", c.Counts.Same)
	}
}

func TestCompareVariablesEmptySides(t *testing.T) {
	// Empty right: every left variable is left-only; Same must be false unless
	// both sides are empty.
	c := CompareVariables([]Variable{{Name: "a", Value: "1"}}, nil)
	if c.Same || c.Counts.LeftOnly != 1 {
		t.Errorf("left-only counts = %+v Same=%v", c.Counts, c.Same)
	}
	both := CompareVariables(nil, nil)
	if !both.Same || len(both.Fields) != 0 {
		t.Errorf("both empty: Same=%v fields=%d", both.Same, len(both.Fields))
	}
}

func TestRenderVariables(t *testing.T) {
	left := []Variable{
		{Name: "a", Value: "1"}, // same
		{Name: "b", Value: "2"}, // value diff
		{Name: "c", Value: "3"}, // left only
	}
	right := []Variable{
		{Name: "a", Value: "1"}, // same
		{Name: "b", Value: "9"}, // value diff
		{Name: "d", Value: "4"}, // right only
	}
	c := CompareVariables(left, right)

	var buf bytes.Buffer
	if err := RenderVariables(&buf, "mysql", "pg", c, false); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "compare variables mysql  vs  pg") {
		t.Error("missing header")
	}
	if !strings.Contains(out, "STATUS") || !strings.Contains(out, "VARIABLE") {
		t.Error("missing table header")
	}
	if !strings.Contains(out, "1 same, 1 left-only, 1 right-only, 1 differing values") {
		t.Errorf("missing/incorrect summary:\n%s", out)
	}
	// Without --show-same no variable row is labelled "same" (only the summary is).
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "same ") {
			t.Errorf("unexpected same row without --show-same: %q", line)
		}
	}

	// showSame adds the matching variable row.
	buf.Reset()
	if err := RenderVariables(&buf, "mysql", "pg", c, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "same  ") {
		t.Error("showSame should include a same-labelled row")
	}
}
