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

func TestTableAttrLevel(t *testing.T) {
	cases := []struct {
		a, b, ea, eb string
		want         Level
	}{
		// equal after alias folding -> Same
		{"utf8mb4", "UTF8", "mysql", "pg", Same},
		{"utf8mb4", "utf8mb4", "mysql", "mysql", Same},
		{"", "", "mysql", "pg", Same},
		// one side blank -> Word (vocabulary gap), regardless of engine
		{"utf8mb4", "", "mysql", "pg", Word},
		{"", "utf8mb4_general_ci", "dm", "mysql", Word},
		{"utf8mb4_general_ci", "utf8mb4_bin", "mysql", "mysql", Diff}, // collations never alias
		// two non-empty different values: same engine is a real diff, cross engine is word
		{"utf8mb4", "latin1", "mysql", "mysql", Diff},
		{"utf8mb4", "latin1", "mysql", "pg", Word},
		{"utf8mb4_bin", "utf8mb4_general_ci", "mysql", "mysql", Diff},
		{"utf8mb4_bin", "utf8mb4_general_ci", "mysql", "pg", Word},
	}
	for _, tc := range cases {
		got := tableAttrLevel(tc.a, tc.b, tc.ea, tc.eb)
		if got != tc.want {
			t.Errorf("tableAttrLevel(%q,%q,%q,%q) = %s, want %s", tc.a, tc.b, tc.ea, tc.eb, got, tc.want)
		}
	}
}

func TestCommentLevel(t *testing.T) {
	cases := []struct {
		a, b string
		want Level
	}{
		{"", "", Same},
		{"  hello  ", "hello", Same},
		{"", "hello", Word},
		{"hello", "", Word},
		{"hello", "world", Diff}, // comments are portable: real text drift is a diff
		{"hello", "HELLO", Diff},
	}
	for _, tc := range cases {
		if got := commentLevel(tc.a, tc.b); got != tc.want {
			t.Errorf("commentLevel(%q,%q) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}

// TestCompareTableAttrsSameEngine pins that a real table-level drift on the
// same engine is a Diff and feeds --fail-on-diff.
func TestCompareTableAttrsSameEngine(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t",
		Charset: "utf8mb4", Collation: "utf8mb4_bin", Comment: "users"}
	right := Table{Engine: "mysql", Name: "t",
		Charset: "utf8mb4", Collation: "utf8mb4_general_ci", Comment: "users"}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 1 {
		t.Fatalf("want one collation diff, got same=%v counts=%+v fields=%+v", rep.Same, rep.Counts, rep.Fields)
	}
	f := rep.Fields[0]
	if f.Kind != "table" || f.Attr != "collation" || f.Level != Diff {
		t.Errorf("unexpected field: %+v", f)
	}
}

// TestCompareTableAttrsCrossEngineWord pins the cross-engine softening: a
// charset/comment that differs only because the two engines scope or store it
// differently must be Word, never Diff, so --fail-on-diff stays clean.
func TestCompareTableAttrsCrossEngineWord(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t",
		Charset: "utf8mb4", Collation: "utf8mb4_bin", Comment: "users"}
	right := Table{Engine: "pg", Name: "t",
		Charset: "UTF8", Collation: "", Comment: ""}
	rep := Compare(left, right)
	if rep.Same {
		t.Fatal("expected table-level word differences")
	}
	if rep.Counts.Diff != 0 {
		t.Errorf("cross-engine table attrs must not produce a Diff, got %+v", rep.Fields)
	}
	if rep.Counts.Word < 2 {
		t.Errorf("want collation + comment Word fields, got %+v", rep.Fields)
	}
	for _, f := range rep.Fields {
		if f.Kind != "table" {
			t.Errorf("unexpected non-table field: %+v", f)
		}
	}
}

func TestCompareTableCommentDiff(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t", Comment: "old"}
	right := Table{Engine: "mysql", Name: "t", Comment: "new"}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 1 {
		t.Fatalf("want one comment diff, got same=%v counts=%+v", rep.Same, rep.Counts)
	}
	if f := rep.Fields[0]; f.Attr != "comment" || f.Left != "old" || f.Right != "new" {
		t.Errorf("unexpected comment field: %+v", f)
	}
}

func TestRender(t *testing.T) {
	rep := Compare(
		Table{Engine: "mysql", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
		Table{Engine: "pg", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "integer"}}},
	)
	var buf bytes.Buffer
	if err := Render(&buf, rep, false); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"compare mysql/db.t  vs  pg/db.t", "WORD", "Summary:", "Tables differ."} {
		if !strings.Contains(out, want) {
			t.Errorf("render output missing %q:\n%s", want, out)
		}
	}
}

// TestRenderData pins the --data block: with Data set the report carries both
// digests and a verdict, and the summary mentions the data outcome; with Data
// nil the output stays the structural-only shape (byte-identical contract).
func TestRenderData(t *testing.T) {
	rep := Compare(
		Table{Engine: "mysql", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
		Table{Engine: "mysql", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
	)
	rep.Data = &DataComparison{
		Left:  DataDigest{Rows: 10, Digest: "aaaa"},
		Right: DataDigest{Rows: 10, Digest: "bbbb"},
		Same:  false, Cols: []string{"id"},
	}
	var buf bytes.Buffer
	if err := Render(&buf, rep, false); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"Data digest (full table, order-independent):", "10 rows, aaaa", "10 rows, bbbb", "result: DIFFER (1 shared columns)", "Data digests differ.", "Tables are structurally identical (strict)."} {
		if !strings.Contains(out, want) {
			t.Errorf("render output missing %q:\n%s", want, out)
		}
	}
	// Same-data verdict and summary wording.
	rep.Data.Same = true
	buf.Reset()
	if err := Render(&buf, rep, false); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "result: MATCH") || !strings.Contains(out, "Data digests match.") {
		t.Errorf("matching data report wrong:\n%s", out)
	}
}

// TestCompareSameFields pins the split the --show-same view relies on:
// every compared attribute lands in exactly one of Fields (differences) and
// SameFields (matches), and neither slice's level contract leaks into the
// other. Readers that expect Fields to be diff-only must keep working.
func TestCompareSameFields(t *testing.T) {
	rep := Compare(
		Table{Engine: "mysql", Name: "t", Cols: []Column{
			{Name: "id", Type: "int(11)"}, {Name: "name", Type: "varchar(32)"},
		}},
		Table{Engine: "mysql", Name: "t", Cols: []Column{
			{Name: "id", Type: "bigint"}, {Name: "name", Type: "varchar(32)"},
		}},
	)
	if rep.Same || rep.Counts.Diff == 0 || rep.Counts.Same == 0 {
		t.Fatalf("want a mixed report, got same=%v counts=%+v", rep.Same, rep.Counts)
	}
	if len(rep.Fields) != rep.Counts.Word+rep.Counts.Diff {
		t.Errorf("Fields len = %d, want word+diff = %d", len(rep.Fields), rep.Counts.Word+rep.Counts.Diff)
	}
	if len(rep.SameFields) != rep.Counts.Same {
		t.Errorf("SameFields len = %d, want same = %d", len(rep.SameFields), rep.Counts.Same)
	}
	for _, f := range rep.Fields {
		if f.Level == Same {
			t.Errorf("difference-only Fields contains a Same field: %+v", f)
		}
	}
	for _, f := range rep.SameFields {
		if f.Level != Same {
			t.Errorf("SameFields contains a non-Same field: %+v", f)
		}
	}
}

// TestRenderShowSame pins the view switch. With no differences the default
// view stays a one-line "No differences.", while --show-same prints every
// matching field as a SAME row and keeps the identical summary. With real
// differences present, SAME rows are appended after DIFF/WORD rows.
func TestRenderShowSame(t *testing.T) {
	identical := Compare(
		Table{Engine: "mysql", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
		Table{Engine: "mysql", Schema: "db", Name: "t", Cols: []Column{{Name: "id", Type: "int(11)"}}},
	)
	if !identical.Same || len(identical.SameFields) == 0 {
		t.Fatalf("identical tables: same=%v sameFields=%d", identical.Same, len(identical.SameFields))
	}
	var def, all bytes.Buffer
	if err := Render(&def, identical, false); err != nil {
		t.Fatal(err)
	}
	if err := Render(&all, identical, true); err != nil {
		t.Fatal(err)
	}
	if got := def.String(); !strings.Contains(got, "No differences.") || strings.Contains(got, "SAME") {
		t.Errorf("default view of identical tables = %q, want No differences. and no SAME rows", got)
	}
	if got := all.String(); strings.Contains(got, "No differences.") ||
		!strings.Contains(got, "SAME") || !strings.Contains(got, "Tables are structurally identical (strict).") ||
		!strings.Contains(got, "Summary:") {
		t.Errorf("--show-same view of identical tables = %q", got)
	}

	mixed := Compare(
		Table{Engine: "mysql", Name: "t", Comment: "old", Cols: []Column{{Name: "id", Type: "int(11)"}}},
		Table{Engine: "mysql", Name: "t", Comment: "new", Cols: []Column{{Name: "id", Type: "bigint"}}},
	)
	var mixedBuf bytes.Buffer
	if err := Render(&mixedBuf, mixed, true); err != nil {
		t.Fatal(err)
	}
	got := mixedBuf.String()
	if !strings.Contains(got, "DIFF") || !strings.Contains(got, "SAME") {
		t.Errorf("--show-same mixed view missing a level:\n%s", got)
	}
	if strings.Index(got, "DIFF") > strings.Index(got, "SAME") {
		t.Errorf("DIFF rows must render before SAME rows:\n%s", got)
	}
}

// TestWithIgnoreColumns pins that --ignore-columns drops every field of a
// named column (including a column missing on one side), case-insensitively,
// and leaves the original report untouched.
func TestWithIgnoreColumns(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t", Cols: []Column{
		{Name: "id", Type: "int(11)"},
		{Name: "Name", Type: "varchar(32)"},
	}}
	right := Table{Engine: "mysql", Name: "t", Cols: []Column{
		{Name: "id", Type: "bigint"},
		{Name: "name", Type: "varchar(64)"},
		{Name: "extra", Type: "int(11)"},
	}}
	rep := Compare(left, right)
	if rep.Counts.Diff != 3 {
		t.Fatalf("fixture diff count = %d, want 3 (id type, Name type, extra missing)", rep.Counts.Diff)
	}
	got := rep.WithIgnore(IgnoreSpec{Columns: []string{" NAME ", "extra"}})
	if got.Counts.Diff != 1 || len(got.Fields) != 1 {
		t.Fatalf("after ignore: diff=%d fields=%d, want 1/1: %+v", got.Counts.Diff, len(got.Fields), got.Fields)
	}
	for _, slice := range [][]Field{got.Fields, got.SameFields} {
		for _, f := range slice {
			if strings.EqualFold(f.Ref, "name") || strings.EqualFold(f.Ref, "extra") {
				t.Errorf("ignored column still present: %+v", f)
			}
		}
	}
	if rep.Counts.Diff != 3 || len(rep.Fields) != 3 {
		t.Error("WithIgnore mutated the original report")
	}
}

// TestWithIgnoreAttrs pins that --ignore-attrs drops the named attribute on
// every object (table-level comment and column-level comment alike), folds
// case/whitespace, and rejects names outside the closed vocabulary.
func TestWithIgnoreAttrs(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t", Comment: "old",
		Cols: []Column{{Name: "id", Type: "int(11)", Comment: "c1"}}}
	right := Table{Engine: "mysql", Name: "t", Comment: "new",
		Cols: []Column{{Name: "id", Type: "bigint", Comment: "c2"}}}
	rep := Compare(left, right)
	if rep.Counts.Diff != 3 {
		t.Fatalf("fixture diff count = %d, want 3 (table comment, type, column comment)", rep.Counts.Diff)
	}
	got := rep.WithIgnore(IgnoreSpec{Attrs: []string{"COMMENT"}})
	if got.Counts.Diff != 1 || got.Same || len(got.Fields) != 1 {
		t.Fatalf("after ignore: diff=%d same=%v fields=%+v", got.Counts.Diff, got.Same, got.Fields)
	}
	if f := got.Fields[0]; f.Kind != "column" || f.Attr != "type" {
		t.Errorf("remaining field = %+v, want the column type diff", f)
	}
	for _, f := range got.SameFields {
		if strings.EqualFold(f.Attr, "comment") {
			t.Errorf("ignored comment attribute still present: %+v", f)
		}
	}
	for _, a := range []string{"comment", " COMMENT ", "type", "charset", "collation",
		"default", "key", "extra", "name", "nullable"} {
		if !IsValidAttr(a) {
			t.Errorf("IsValidAttr(%q) = false, want true", a)
		}
	}
	for _, a := range []string{"comments", "in right table", "", "character_set"} {
		if IsValidAttr(a) {
			t.Errorf("IsValidAttr(%q) = true, want false", a)
		}
	}
}

// TestWithIgnoreCounts pins the CI-relevant rule: dropping the only real
// difference recomputes Same and Diff from what remains, so --fail-on-diff
// reads zero diffs. The unfiltered report keeps its original verdict.
func TestWithIgnoreCounts(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t", Comment: "x",
		Cols: []Column{{Name: "id", Type: "int(11)"}}}
	right := Table{Engine: "mysql", Name: "t", Comment: "y",
		Cols: []Column{{Name: "id", Type: "int(11)"}}}
	rep := Compare(left, right)
	if rep.Same || rep.Counts.Diff != 1 {
		t.Fatalf("fixture: same=%v diff=%d, want false/1", rep.Same, rep.Counts.Diff)
	}
	got := rep.WithIgnore(IgnoreSpec{Attrs: []string{"comment"}})
	if !got.Same || got.Counts.Diff != 0 || got.Counts.Word != 0 || len(got.Fields) != 0 {
		t.Errorf("after ignore: same=%v counts=%+v fields=%+v", got.Same, got.Counts, got.Fields)
	}
	if got.Counts.Same != len(got.SameFields) {
		t.Errorf("same count %d != SameFields len %d", got.Counts.Same, len(got.SameFields))
	}
	if !rep.Same && rep.Counts.Diff != 1 {
		t.Error("original report verdict changed")
	}
}

// TestWithIgnoreCombined pins that column and attribute rules compose as a
// union: a field is dropped if either rule matches.
func TestWithIgnoreCombined(t *testing.T) {
	left := Table{Engine: "mysql", Name: "t", Comment: "x", Cols: []Column{
		{Name: "id", Type: "int(11)"}, {Name: "skipme", Type: "varchar(32)", Comment: "a"},
	}}
	right := Table{Engine: "mysql", Name: "t", Comment: "y", Cols: []Column{
		{Name: "id", Type: "bigint"}, {Name: "skipme", Type: "varchar(64)", Comment: "b"},
	}}
	rep := Compare(left, right) // table comment, id type, skipme type, skipme comment
	if rep.Counts.Diff != 4 {
		t.Fatalf("fixture diff = %d, want 4", rep.Counts.Diff)
	}
	got := rep.WithIgnore(IgnoreSpec{
		Columns: []string{"skipme"},
		Attrs:   []string{"comment"},
	})
	if got.Counts.Diff != 1 || got.Same || len(got.Fields) != 1 {
		t.Fatalf("combined ignore: diff=%d same=%v fields=%+v", got.Counts.Diff, got.Same, got.Fields)
	}
	if f := got.Fields[0]; f.Ref != "id" || f.Attr != "type" {
		t.Errorf("remaining field = %+v, want id/type", f)
	}
}
