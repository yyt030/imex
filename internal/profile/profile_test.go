package profile

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imex/internal/backend"
)

func TestCollectorNumericMinMaxAndDistinct(t *testing.T) {
	p := &Profile{}
	c := &Collector{
		prof:   p,
		kinds:  []StatKind{StatNumber, StatText},
		seen:   []map[string]bool{{}, {}},
		capped: []bool{false, false},
		capN:   100,
	}
	p.Columns = []ColumnProfile{{Name: "n", Kind: StatNumber}, {Name: "s", Kind: StatText}}
	rows := [][]any{
		{int64(10), "pear"},
		{int64(2), "apple"},
		{int64(100), "banana"},
		{nil, nil},
		{int64(2), "apple"},
	}
	for _, r := range rows {
		c.AddRow(r)
	}
	got := c.Result()
	n := got.Columns[0]
	if n.Min != "2" || n.Max != "100" {
		t.Errorf("numeric min/max = %q/%q, want 2/100", n.Min, n.Max)
	}
	if n.Distinct != 3 || n.Nulls != 1 || n.Count != 4 {
		t.Errorf("n distinct/nulls/count = %d/%d/%d", n.Distinct, n.Nulls, n.Count)
	}
	s := got.Columns[1]
	if s.Min != "apple" || s.Max != "pear" || s.Distinct != 3 {
		t.Errorf("text min/max/distinct = %q/%q/%d", s.Min, s.Max, s.Distinct)
	}
	if got.Rows != 5 {
		t.Errorf("rows = %d, want 5", got.Rows)
	}
}

func TestCollectorEncodingSentinels(t *testing.T) {
	p := &Profile{Columns: []ColumnProfile{{Name: "v", Kind: StatText}}}
	c := &Collector{prof: p, kinds: []StatKind{StatText},
		seen: []map[string]bool{{}}, capped: []bool{false}, capN: 100}
	c.AddRow([]any{"ok"})
	c.AddRow([]any{string([]byte{0xff, 0xfe})}) // invalid utf8
	c.AddRow([]any{"a" + string(rune(0xFFFD))}) // real replacement char
	c.AddRow([]any{"a\x00b"})                   // NUL byte
	got := c.Result().Columns[0]
	if got.InvalidUTF8 != 1 {
		t.Errorf("invalid_utf8 = %d, want 1", got.InvalidUTF8)
	}
	if got.ReplacementChar != 1 {
		t.Errorf("u_fffd = %d, want 1", got.ReplacementChar)
	}
	if got.NULBytes != 1 {
		t.Errorf("nul_bytes = %d, want 1", got.NULBytes)
	}
}

func TestCollectorDistinctCap(t *testing.T) {
	p := &Profile{Columns: []ColumnProfile{{Name: "v", Kind: StatText}}}
	c := &Collector{prof: p, kinds: []StatKind{StatText},
		seen: []map[string]bool{{}}, capped: []bool{false}, capN: 3}
	for i := 0; i < 100; i++ {
		c.AddRow([]any{string(rune('a'+i%26)) + string(rune(i))})
	}
	got := c.Result().Columns[0]
	if !got.Truncated || got.Distinct != 3 {
		t.Errorf("cap: truncated=%v distinct=%d", got.Truncated, got.Distinct)
	}
}

func TestStatKindNumberVsBinary(t *testing.T) {
	// A float column must be numeric; a BLOB binary. Uses MySQL backend.
	be := backend.Must(backend.Normalize("mysql"))
	if k := statKind(be, "DECIMAL"); k != StatNumber {
		t.Errorf("DECIMAL kind = %s", k)
	}
	if k := statKind(be, "BLOB"); k != StatBinary {
		t.Errorf("BLOB kind = %s", k)
	}
	if k := statKind(be, "VARCHAR"); k != StatText {
		t.Errorf("VARCHAR kind = %s", k)
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	profiles := []*Profile{
		{Engine: "mysql", Table: "b", Rows: 3, Columns: []ColumnProfile{{Name: "id", Type: "INT", Kind: StatNumber, Count: 3, Min: "1", Max: "9"}}},
		{Engine: "mysql", Table: "a", Rows: 2, Columns: []ColumnProfile{{Name: "v", Type: "VARCHAR", Kind: StatText, Count: 2, MaxLen: 10}}},
	}
	path := filepath.Join(t.TempDir(), "p.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range profiles {
		if err := Write(f, p); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Table != "a" || got[1].Table != "b" { // sorted by table
		t.Errorf("read/sort wrong: %v", got)
	}
}

func TestCompareProfilesDetectsDrift(t *testing.T) {
	left := []*Profile{{
		Table: "users", Rows: 100,
		Columns: []ColumnProfile{
			{Name: "id", Type: "INT", Kind: StatNumber, Min: "1", Max: "100", Distinct: 100},
			{Name: "name", Type: "VARCHAR", Kind: StatText, MaxLen: 20, Nulls: 0},
			{Name: "gone", Type: "VARCHAR", Kind: StatText},
		},
	}}
	right := []*Profile{{
		Table: "users", Rows: 100,
		Columns: []ColumnProfile{
			{Name: "id", Type: "INT", Kind: StatNumber, Min: "1", Max: "100", Distinct: 100},
			{Name: "name", Type: "VARCHAR", Kind: StatText, MaxLen: 8, ReplacementChar: 7}, // truncated + mojibake
			{Name: "added", Type: "INT", Kind: StatNumber},
		},
	}}
	rep := CompareProfiles(left, right)
	if rep.Same || rep.Counts.Changed != 1 {
		t.Fatalf("expected 1 changed table, got %+v", rep.Counts)
	}
	fields := map[string]bool{}
	for _, d := range rep.Tables[0].Diffs {
		fields[d.Scope+"/"+d.Field] = true
	}
	for _, want := range []string{"(table)/rows", "name/max_len", "name/u_fffd", "gone/column", "added/column"} {
		// rows unchanged, so drop that expectation: assert the real ones.
		if want == "(table)/rows" {
			continue
		}
		if !fields[want] {
			t.Errorf("missing diff %q in %v", want, fields)
		}
	}
}

func TestCompareProfilesIdentical(t *testing.T) {
	p := &Profile{Table: "t", Rows: 5, Columns: []ColumnProfile{{Name: "a", Type: "INT", Min: "1", Max: "5"}}}
	rep := CompareProfiles([]*Profile{p}, []*Profile{p})
	if !rep.Same || rep.Counts.Same != 1 {
		t.Errorf("expected identical, got %+v", rep.Counts)
	}
}

func TestRenderReport(t *testing.T) {
	left := []*Profile{{Table: "t", Rows: 1, Columns: []ColumnProfile{{Name: "a", Type: "INT", Min: "1", Max: "1"}}}}
	right := []*Profile{{Table: "t", Rows: 1, Columns: []ColumnProfile{{Name: "a", Type: "INT", Min: "2", Max: "2"}}}}
	rep := CompareProfiles(left, right)
	var b bytes.Buffer
	if err := Render(&b, rep, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "[CHANGED]") || !strings.Contains(b.String(), "min") {
		t.Errorf("render missing expected content: %s", b.String())
	}
}

// Keep rand imported for a deterministic smoke of many rows (guards no panic).
func TestCollectorManyRows(t *testing.T) {
	p := &Profile{Columns: []ColumnProfile{{Name: "v", Kind: StatNumber}}}
	c := &Collector{prof: p, kinds: []StatKind{StatNumber}, seen: []map[string]bool{{}}, capped: []bool{false}, capN: 10000}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 1000; i++ {
		c.AddRow([]any{r.Intn(1000)})
	}
	if c.Result().Rows != 1000 {
		t.Errorf("rows mismatch")
	}
}
