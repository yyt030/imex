package sqlfuzz

import (
	"reflect"
	"testing"
)

func TestSplitSQLStatements(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "line-end semicolons",
			in:   "SELECT 1;\nSELECT 2;\nSELECT 3;\n",
			want: []string{"SELECT 1", "SELECT 2", "SELECT 3"},
		},
		{
			name: "semicolon with trailing spaces",
			in:   "SELECT 1;   \n\tSELECT 2;\t\n",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "semicolon inside string stays",
			in:   "SELECT 'a;b';\nSELECT 'x;y;z';\n",
			want: []string{"SELECT 'a;b'", "SELECT 'x;y;z'"},
		},
		{
			name: "semicolon inside double quote and backtick",
			in:   "SELECT \"a;b\" FROM `we;ird`;\n",
			want: []string{"SELECT \"a;b\" FROM `we;ird`"},
		},
		{
			name: "multi-line statement split only at line-end semicolon",
			in:   "SELECT id, name\nFROM users\nWHERE id = 1;\nSELECT COUNT(*) FROM orders;\n",
			want: []string{
				"SELECT id, name\nFROM users\nWHERE id = 1",
				"SELECT COUNT(*) FROM orders",
			},
		},
		{
			name: "semicolon inside line comment",
			in:   "SELECT 1; -- trailing; comment\nSELECT 2; # another; comment\n",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "semicolon inside block comment",
			in:   "/* old; query */\nSELECT 1;\n/* mid; block */ SELECT 2;\n",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "empty and comment-only fragments dropped",
			in:   "\n;\n-- just a comment;\nSELECT 1;\n\n;\n",
			want: []string{"SELECT 1"},
		},
		{
			name: "final statement without trailing semicolon",
			in:   "SELECT 1;\nSELECT 2",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "single statement",
			in:   "SELECT 1;\n",
			want: []string{"SELECT 1"},
		},
		{
			name: "DML mix",
			in:   "UPDATE users SET v = v + 1 WHERE id = 1;\nDELETE FROM orders WHERE id = 9;\nINSERT INTO t VALUES (1, 'a;b');\n",
			want: []string{
				"UPDATE users SET v = v + 1 WHERE id = 1",
				"DELETE FROM orders WHERE id = 9",
				"INSERT INTO t VALUES (1, 'a;b')",
			},
		},
		{
			name: "empty input",
			in:   "",
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitSQLStatements(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("SplitSQLStatements() = %#v, want %#v", got, tc.want)
			}
		})
	}
}
