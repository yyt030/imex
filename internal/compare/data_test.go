package compare

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestCellText(t *testing.T) {
	cases := []struct {
		v    any
		want string
	}{
		{[]byte("42"), "42"},
		{"42", "42"},
		{int64(42), "42"},
		{int32(42), "42"},
		{uint64(42), "42"},
		{float64(1.5), "1.5"},
		{float32(1.5), "1.5"},
		{true, "1"},
		{false, "0"},
		{time.Date(2026, 3, 15, 10, 30, 0, 0, time.UTC), "2026-03-15T10:30:00Z"},
	}
	for _, c := range cases {
		if got := cellText(c.v); got != c.want {
			t.Errorf("cellText(%T %v) = %q, want %q", c.v, c.v, got, c.want)
		}
	}
}

func TestNormalizeDecimal(t *testing.T) {
	cases := [][2]string{
		{"1.2300", "1.23"}, {"-0.00", "0"}, {".5", "0.5"},
		{"0042", "42"}, {"1e3", "1000"}, {"+7", "7"}, {"-7.10", "-7.1"},
	}
	for _, c := range cases {
		if got := normalizeDecimal(c[0]); got != c[1] {
			t.Errorf("normalizeDecimal(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestNormalizeTemporal(t *testing.T) {
	cases := [][2]string{
		{"2026-03-15 10:30:00", "2026-03-15T10:30:00Z"},
		{"2026-03-15", "2026-03-15T00:00:00Z"},
		{"2026-03-15T10:30:00Z", "2026-03-15T10:30:00Z"},
		{"not a date", "not a date"},
	}
	for _, c := range cases {
		if got := normalizeTemporal(c[0]); got != c[1] {
			t.Errorf("normalizeTemporal(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestEncodeRowCrossEngineInt(t *testing.T) {
	// MySQL wire text []byte("0042") and a pgx int64(42) for canon family
	// "integer" must encode to identical bytes.
	cols := []Column{{Name: "id", Type: "int(11)"}}
	a := encodeRow(nil, []any{[]byte("0042")}, cols)
	b := encodeRow(nil, []any{int64(42)}, cols)
	if !bytes.Equal(a, b) {
		t.Errorf("int encodings differ: %v vs %v", a, b)
	}
	// A decimal column keeps a decimal family tag; float vs int differ too.
	dec := encodeRow(nil, []any{[]byte("1.50")}, []Column{{Name: "v", Type: "decimal(10,2)"}})
	flt := encodeRow(nil, []any{[]byte("1.50")}, []Column{{Name: "v", Type: "double"}})
	if bytes.Equal(dec, flt) {
		t.Error("decimal and float families must carry different tags")
	}
}

func TestEncodeRowNullVsEmpty(t *testing.T) {
	cols := []Column{{Name: "v", Type: "varchar(32)"}}
	null := encodeRow(nil, []any{nil}, cols)
	empty := encodeRow(nil, []any{[]byte("")}, cols)
	if bytes.Equal(null, empty) {
		t.Error("NULL and empty string must encode differently")
	}
	if null[0] != tagNull {
		t.Errorf("NULL tag = %d, want %d", null[0], tagNull)
	}
}

func TestDigestOrderIndependent(t *testing.T) {
	cols := []Column{{Name: "id", Type: "int(11)"}, {Name: "v", Type: "varchar(32)"}}
	rowA := encodeRow(nil, []any{int64(1), []byte("a")}, cols)
	rowB := encodeRow(nil, []any{int64(2), []byte("b")}, cols)
	rowC := encodeRow(nil, []any{int64(3), []byte("c")}, cols)

	var d1, d2 Digest
	for _, r := range [][]byte{rowA, rowB, rowC} {
		d1.addRow(r)
	}
	for _, r := range [][]byte{rowC, rowA, rowB} {
		d2.addRow(r)
	}
	if d1.result() != d2.result() {
		t.Errorf("order changed digest: %+v vs %+v", d1.result(), d2.result())
	}

	// Repeated rows contribute repeatedly (addition, not XOR): two identical
	// rows must differ from one.
	var one, twice Digest
	one.addRow(rowA)
	twice.addRow(rowA)
	twice.addRow(rowA)
	if one.result() == twice.result() || one.result().Rows == twice.result().Rows {
		t.Error("repeated rows must change both row count and digest")
	}

	// Different row sets must not collide.
	var other Digest
	other.addRow(rowA)
	other.addRow(rowB)
	other.addRow(encodeRow(nil, []any{int64(4), []byte("d")}, cols))
	if d1.result() == other.result() {
		t.Error("different row sets produced the same digest")
	}
}

func TestDigestColumns(t *testing.T) {
	left := Table{Cols: []Column{
		{Name: "ID", Type: "int"}, {Name: "name", Type: "varchar(32)"}, {Name: "only_l", Type: "int"},
	}}
	right := Table{Cols: []Column{
		{Name: "id", Type: "integer"}, {Name: "NAME", Type: "character varying(32)"}, {Name: "only_r", Type: "int"},
	}}

	got, err := DigestColumns(left, right, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.EqualFold(got[0].Name, "ID") || !strings.EqualFold(got[1].Name, "name") {
		t.Errorf("shared columns = %v, want ID/name in left order", got)
	}

	ignored, err := DigestColumns(left, right, []string{"NAME"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ignored) != 1 || !strings.EqualFold(ignored[0].Name, "ID") {
		t.Errorf("after ignore = %v, want only ID", ignored)
	}

	if _, err := DigestColumns(left, right, []string{"id", "name"}); err == nil {
		t.Error("empty shared column set must be an error")
	}
}

func TestCompareData(t *testing.T) {
	l := DataDigest{Rows: 3, Digest: "abc"}
	if !CompareData(l, DataDigest{Rows: 3, Digest: "abc"}).Same {
		t.Error("identical digests must be Same")
	}
	if CompareData(l, DataDigest{Rows: 3, Digest: "abd"}).Same {
		t.Error("different fingerprint must differ")
	}
	if CompareData(l, DataDigest{Rows: 2, Digest: "abc"}).Same {
		t.Error("different row count must differ")
	}
}

func TestDataSelect(t *testing.T) {
	cols := []Column{{Name: "id", Type: "int"}, {Name: "user name", Type: "text"}}
	if got := dataSelect("mysql", "db1", "users", cols); got != "SELECT `id`, `user name` FROM `db1`.`users`" {
		t.Errorf("mysql select = %q", got)
	}
	if got := dataSelect("pg", "db1", "users", cols); got != `SELECT "id", "user name" FROM "users"` {
		t.Errorf("pg select = %q", got)
	}
	if got := dataSelect("mssql", "db1", "users", cols); got != `SELECT [id], [user name] FROM [users]` {
		t.Errorf("mssql select = %q", got)
	}
}
