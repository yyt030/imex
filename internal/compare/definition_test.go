package compare

import (
	"strings"
	"testing"
)

func TestNormaliseDefinitionLines(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "whitespace case and semicolons folded",
			in:   "CREATE VIEW v AS\r\n\tSELECT  id,   name\nFROM   users;\n\n",
			want: []string{"create view v as", "select id, name", "from users"},
		},
		{
			name: "whole line comments dropped",
			in:   "-- header comment\nCREATE VIEW v AS\n/* block */\nSELECT 1;\n# hash comment\n",
			want: []string{"create view v as", "select 1"},
		},
		{
			name: "empty input",
			in:   "  \n\n ;\n",
			want: []string{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := NormaliseDefinitionLines(c.in)
			if len(got) != len(c.want) {
				t.Fatalf("lines = %q, want %q", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("line %d = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestCompareDefinition(t *testing.T) {
	mk := func(engine, name string, lines ...string) DefinitionText {
		return DefinitionText{Engine: engine, Name: name, Lines: lines}
	}

	t.Run("identical", func(t *testing.T) {
		rep := CompareDefinition("view",
			mk("mysql", "v", "create view v as", "select 1"),
			mk("mysql", "v", "create view v as", "select 1"))
		if !rep.Same || rep.Counts.Diff != 0 || rep.Counts.Same != 2 {
			t.Fatalf("want Same with 2 same lines, got %+v", rep)
		}
		if len(rep.Lines) != 0 {
			t.Errorf("diff lines = %d, want 0", len(rep.Lines))
		}
	})

	t.Run("one body line differs", func(t *testing.T) {
		rep := CompareDefinition("procedure",
			mk("mysql", "p", "create procedure p()", "begin", "select 1", "end"),
			mk("mysql", "p", "create procedure p()", "begin", "select 2", "end"))
		if rep.Same || rep.Counts.Diff != 1 || rep.Counts.Same != 3 {
			t.Fatalf("want 1 diff / 3 same, got %+v", rep)
		}
		if len(rep.Lines) != 1 || rep.Lines[0].Seq != 3 || rep.Lines[0].Left != "select 1" || rep.Lines[0].Right != "select 2" {
			t.Errorf("diff line = %+v, want seq 3 select 1 vs select 2", rep.Lines)
		}
	})

	t.Run("line count differs", func(t *testing.T) {
		rep := CompareDefinition("function",
			mk("pg", "f", "create function f()", "return 1"),
			mk("pg", "f", "create function f()", "return 1", "extra line"))
		if rep.Same || rep.Counts.Diff != 1 {
			t.Fatalf("want 1 diff for extra trailing line, got %+v", rep)
		}
		last := rep.Lines[len(rep.Lines)-1]
		if last.Left != "" || last.Right != "extra line" {
			t.Errorf("extra row = %+v, want absent vs extra line", last)
		}
	})
}

func TestRenderDefinition(t *testing.T) {
	left := DefinitionText{Engine: "mysql", Schema: "db1", Name: "v", Lines: []string{"create view v as", "select 1"}}
	right := DefinitionText{Engine: "mysql", Schema: "db1", Name: "v", Lines: []string{"create view v as", "select 2"}}
	rep := CompareDefinition("view", left, right)

	var sb strings.Builder
	if err := RenderDefinition(&sb, rep, false); err != nil {
		t.Fatalf("RenderDefinition: %v", err)
	}
	out := sb.String()
	for _, want := range []string{"compare view mysql/db1.v  vs  mysql/db1.v", "select 1", "select 2", "1 differing lines", "Definitions differ."} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "create view v as") {
		t.Error("default view must list only differing lines")
	}

	sb.Reset()
	if err := RenderDefinition(&sb, rep, true); err != nil {
		t.Fatalf("RenderDefinition(showSame): %v", err)
	}
	if !strings.Contains(sb.String(), "create view v as") {
		t.Error("--show-same must list matching lines too")
	}
}
