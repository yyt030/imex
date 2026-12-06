package compare

import (
	"bytes"
	"strings"
	"testing"
)

func TestCanonType(t *testing.T) {
	cases := []struct {
		raw    string
		family string
		width  string
	}{
		{"int(11)", "integer", ""},
		{"integer", "integer", ""},
		{"bigint(20) unsigned", "integer", ""},
		{"varchar(64)", "string", "64"},
		{"character varying", "string", ""},
		{"NUMBER(10,2)", "decimal", "10,2"},
		{"numeric(18,4)", "decimal", "18,4"},
		{"decimal(10, 2)", "decimal", "10,2"},
		{"NUMBER", "integer", ""},
		{"bit(1)", "bool", ""},
		{"bit(8)", "binary", "8"},
		{"bytea", "binary", ""},
		{"timestamp without time zone", "timestamp", ""},
		{"datetime(6)", "datetime", "6"},
		{"datetime(3)", "datetime", "3"},
		{"enum('a','b')", "other:enum", "'a','b'"},
		{"set('x','y')", "other:set", "'x','y'"},
	}
	for _, tc := range cases {
		got := canon(tc.raw)
		if got.Family != tc.family || got.Width != tc.width {
			t.Errorf("canon(%q) = {%s,%s}, want {%s,%s}", tc.raw, got.Family, got.Width, tc.family, tc.width)
		}
	}
}

func TestTypeLevel(t *testing.T) {
	cases := []struct {
		a, b string
		want Level
	}{
		{"int(11)", "integer", Word},
		{"int(11)", "bigint", Diff},
		{"varchar(64)", "varchar(64)", Same},
		{"varchar(64)", "character varying", Diff}, // width vs unbounded
		{"character varying", "varchar", Word},
		{"NUMBER(10,2)", "decimal(10,2)", Word},
		{"decimal(10,2)", "decimal(10,3)", Diff},
		{"timestamp without time zone", "datetime", Word}, // same wall-clock concept, different spelling
		{"datetime(3)", "datetime(6)", Diff},              // fractional-second precision is a real difference
		{"datetime(3)", "timestamp(3)", Word},             // same precision, cross-engine spelling
		{"enum('a','b')", "enum('a','b')", Same},
		{"enum('a','b')", "enum('a','b','c')", Diff}, // member set changes what the column accepts
		{"enum('a','b')", "enum('b','a')", Diff},     // enum ordinal encoding depends on order
		{"set('x','y')", "set('x','z')", Diff},
	}
	for _, tc := range cases {
		got := typeLevel(Column{Type: tc.a}, Column{Type: tc.b})
		if got != tc.want {
			t.Errorf("typeLevel(%q,%q) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestNullableLevel(t *testing.T) {
	cases := []struct {
		a, b string
		want Level
	}{
		{"YES", "Y", Same},
		{"YES", "1", Same},
		{"YES", "NO", Diff},
		{"", "", Same},
	}
	for _, tc := range cases {
		if got := nullableLevel(tc.a, tc.b); got != tc.want {
			t.Errorf("nullableLevel(%q,%q) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCharsetLevel(t *testing.T) {
	cases := []struct {
		a, b string
		want Level
	}{
		{"utf8mb4", "utf8mb4", Same},
		{"utf8mb4", "UTF8MB4", Same}, // names are case-insensitive identifiers
		{"", "", Same},
		{"utf8mb4", "", Word}, // engine reports nothing on this side
		{"", "utf8mb4_general_ci", Word},
		{"utf8mb4", "utf8mb4_general_ci", Diff},
		{"UTF8", "utf8mb4", Same},                   // PG UTF8 == MySQL utf8mb4, same 1-4 byte encoding
		{"utf8mb3", "utf8mb4", Diff},                // 3-byte vs 4-byte, not folded
		{"UTF8", "utf8mb3", Diff},                   // PG full UTF-8 vs MySQL's 3-byte cap
		{"utf8mb4_general_ci", "utf8mb4_bin", Diff}, // collations are never aliased
	}
	for _, tc := range cases {
		if got := charsetLevel(tc.a, tc.b); got != tc.want {
			t.Errorf("charsetLevel(%q,%q) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCompareCharsetCollation(t *testing.T) {
	left := Table{
		Engine: "mysql", Name: "t",
		Cols: []Column{{Name: "name", Type: "varchar(64)", Charset: "utf8mb4", Collation: "utf8mb4_bin"}},
	}
	right := Table{
		Engine: "mysql", Name: "t",
		Cols: []Column{{Name: "name", Type: "varchar(64)", Charset: "utf8mb4", Collation: "utf8mb4_general_ci"}},
	}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 1 {
		t.Fatalf("want one charset-family diff, got same=%v counts=%+v fields=%+v", rep.Same, rep.Counts, rep.Fields)
	}
	f := rep.Fields[0]
	if f.Attr != "collation" || f.Left != "utf8mb4_bin" || f.Right != "utf8mb4_general_ci" || f.Level != Diff {
		t.Errorf("unexpected collation field: %+v", f)
	}
}

func TestCompareSame(t *testing.T) {
	left := Table{
		Engine: "mysql", Schema: "db", Name: "t",
		Cols: []Column{
			{Name: "id", Ordinal: 1, Type: "int(11)", Nullable: "NO", Key: "PRI"},
			{Name: "name", Ordinal: 2, Type: "varchar(64)", Nullable: "YES"},
		},
		Idx: []Index{
			{Name: "PRIMARY", NonUnique: "0", Cols: []IndexCol{{1, "id"}}},
		},
	}
	right := Table{
		Engine: "mysql", Schema: "db", Name: "t",
		Cols: []Column{
			{Name: "id", Ordinal: 1, Type: "int(11)", Nullable: "NO", Key: "PRI"},
			{Name: "name", Ordinal: 2, Type: "varchar(64)", Nullable: "YES"},
		},
		Idx: []Index{
			{Name: "PRIMARY", NonUnique: "0", Cols: []IndexCol{{1, "id"}}},
		},
	}
	rep := Compare(left, right)
	if !rep.Same {
		t.Errorf("expected Same, got %d fields: %+v", len(rep.Fields), rep.Fields)
	}
}

func TestCompareCrossEngineWord(t *testing.T) {
	left := Table{
		Engine: "mysql", Name: "t",
		Cols: []Column{
			{Name: "id", Ordinal: 1, Type: "int(11)", Nullable: "NO", Key: "PRI"},
		},
	}
	right := Table{
		Engine: "pg", Name: "t",
		Cols: []Column{
			{Name: "id", Ordinal: 1, Type: "integer", Nullable: "NO", Key: "PRI"},
		},
	}
	rep := Compare(left, right)
	if rep.Same {
		t.Fatal("cross-engine word difference must not be Same under strict equality")
	}
	if rep.Counts.Word == 0 || rep.Counts.Diff != 0 {
		t.Errorf("want only Word fields, got same=%d word=%d diff=%d", rep.Counts.Same, rep.Counts.Word, rep.Counts.Diff)
	}
}

func TestCompareMissingColumnAndDiff(t *testing.T) {
	left := Table{
		Engine: "mysql", Name: "t",
		Cols: []Column{
			{Name: "id", Type: "int(11)"},
			{Name: "gone", Type: "varchar(32)"},
		},
	}
	right := Table{
		Engine: "mysql", Name: "t",
		Cols: []Column{
			{Name: "id", Type: "bigint"},
		},
	}
	rep := Compare(left, right)
	if rep.Same {
		t.Fatal("expected differences")
	}
	if rep.Counts.Diff < 2 {
		t.Errorf("want at least 2 diffs (missing column + type), got %d", rep.Counts.Diff)
	}
	found := map[string]bool{}
	for _, f := range rep.Fields {
		if f.Kind == "missing column" && f.Ref == "gone" {
			found["missing"] = true
		}
		if f.Attr == "type" && f.Ref == "id" && f.Level == Diff {
			found["type"] = true
		}
	}
	if !found["missing"] || !found["type"] {
		t.Errorf("missing expected fields: %+v", rep.Fields)
	}
}

func TestCompareIndexColumns(t *testing.T) {
	left := Table{Engine: "pg", Name: "t", Idx: []Index{
		{Name: "idx_ab", NonUnique: "1", Cols: []IndexCol{{1, "a"}, {2, "b"}}},
	}}
	right := Table{Engine: "pg", Name: "t", Idx: []Index{
		{Name: "idx_ab", NonUnique: "1", Cols: []IndexCol{{1, "b"}, {2, "a"}}},
	}}
	rep := Compare(left, right)
	if rep.Same {
		t.Fatal("column order change must be a diff")
	}
	// Different key order means different signatures, so each index is reported
	// as missing on the opposite side.
	missing := 0
	for _, f := range rep.Fields {
		if f.Kind == "missing index" && f.Level == Diff {
			missing++
		}
	}
	if missing != 2 {
		t.Errorf("expected 2 missing-index diffs, got %+v", rep.Fields)
	}
}

func TestCompareDuplicateIndexSignatures(t *testing.T) {
	// MySQL allows k1(a) and k2(a) on the same column under different names.
	// The signature is a multiset: left has two, right has one, so the surplus
	// must surface as a real Diff. The old map[string]Index form dropped the
	// duplicate and emitted two identical Word rows instead.
	left := Table{Engine: "mysql", Name: "t", Idx: []Index{
		{Name: "k1", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
		{Name: "k2", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
	}}
	right := Table{Engine: "mysql", Name: "t", Idx: []Index{
		{Name: "k1", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
	}}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 1 || rep.Counts.Word != 0 {
		t.Fatalf("want 1 diff 0 word, got same=%v counts=%+v fields=%+v", rep.Same, rep.Counts, rep.Fields)
	}
	f := rep.Fields[0]
	if f.Kind != "missing index" || f.Ref != "k2" || f.Attr != "in right table" {
		t.Errorf("unexpected surplus field: %+v", f)
	}
}

func TestCompareDuplicateIndexSignaturesBalanced(t *testing.T) {
	// Two indexes on each side with the same signature but different names:
	// pairing in sorted name order yields exactly two Word name fields, no
	// missing-index rows and no duplicates.
	left := Table{Engine: "mysql", Name: "t", Idx: []Index{
		{Name: "k2", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
		{Name: "k1", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
	}}
	right := Table{Engine: "mysql", Name: "t", Idx: []Index{
		{Name: "k3", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
		{Name: "k4", NonUnique: "1", Cols: []IndexCol{{1, "a"}}},
	}}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 0 || rep.Counts.Word != 2 {
		t.Fatalf("want 0 diff 2 word, got same=%v counts=%+v fields=%+v", rep.Same, rep.Counts, rep.Fields)
	}
	refs := map[string]bool{}
	for _, f := range rep.Fields {
		refs[f.Ref] = true
		if f.Kind != "index" || f.Attr != "name" {
			t.Errorf("unexpected field: %+v", f)
		}
	}
	if !refs["k1"] || !refs["k2"] {
		t.Errorf("want one Word per left index, got refs=%v", refs)
	}
}

func TestBuildType(t *testing.T) {
	cases := []struct {
		word, width, prec, scale, want string
	}{
		{"varchar", "64", "", "", "varchar(64)"},
		{"numeric", "", "10", "2", "numeric(10,2)"},
		{"int", "11", "", "", "int"},
		{"int(11)", "", "", "", "int(11)"},
		{"character varying", "", "", "", "character varying"},
	}
	for _, tc := range cases {
		if got := buildType(tc.word, tc.width, tc.prec, tc.scale); got != tc.want {
			t.Errorf("buildType(%q,%q,%q,%q) = %q, want %q", tc.word, tc.width, tc.prec, tc.scale, got, tc.want)
		}
	}
}

func TestRender(t *testing.T) {
	rep := Compare(
		Table{Engine: "mysql", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
		Table{Engine: "pg", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "integer"}}},
	)
	var buf bytes.Buffer
	if err := Render(&buf, rep); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"compare mysql/db.t  vs  pg/db.t", "WORD", "Summary:", "Tables differ."} {
		if !strings.Contains(out, want) {
			t.Errorf("render output missing %q:\n%s", want, out)
		}
	}
}
