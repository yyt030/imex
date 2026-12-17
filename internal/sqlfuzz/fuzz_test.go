package sqlfuzz

import (
	"strings"
	"testing"
	"time"
)

func TestCompareOrderedIdentical(t *testing.T) {
	cols := []string{"id", "name"}
	left := Result{Columns: cols, Rows: [][]any{{"1", "alice"}, {"2", "bob"}}}
	right := Result{Columns: cols, Rows: [][]any{{"1", "alice"}, {"2", "bob"}}}
	same, diff := CompareOrdered(left, right)
	if !same || diff != nil {
		t.Fatalf("want same, got same=%v diff=%+v", same, diff)
	}
}

func TestCompareOrderedRowOrderMatters(t *testing.T) {
	cols := []string{"id"}
	left := Result{Columns: cols, Rows: [][]any{{"1"}, {"2"}}}
	right := Result{Columns: cols, Rows: [][]any{{"2"}, {"1"}}}
	same, diff := CompareOrdered(left, right)
	if same || diff == nil {
		t.Fatal("row-order change must be a diff in ordered mode")
	}
	if diff.Row != 1 || diff.Left != "1" || diff.Right != "2" {
		t.Fatalf("unexpected first diff: %+v", diff)
	}
}

func TestCompareOrderedNullVsEmpty(t *testing.T) {
	cols := []string{"v"}
	left := Result{Columns: cols, Rows: [][]any{{nil}}}
	right := Result{Columns: cols, Rows: [][]any{{""}}}
	same, diff := CompareOrdered(left, right)
	if same || diff == nil {
		t.Fatal("NULL and empty string must differ")
	}
}

func TestCompareOrderedNumericNormalisation(t *testing.T) {
	cols := []string{"n"}
	left := Result{Columns: cols, Rows: [][]any{{"0042"}}}
	right := Result{Columns: cols, Rows: [][]any{{int64(42)}}}
	same, _ := CompareOrdered(left, right)
	// normalizeCell turns both into "42".
	if !same {
		t.Fatal("numerically equivalent cells should compare same")
	}
}

func TestCompareOrderedErrors(t *testing.T) {
	left := Result{ErrText: "ERROR 1146: table missing"}
	right := Result{ErrText: "ERROR 1146: table missing"}
	if same, _ := CompareOrdered(left, right); !same {
		t.Fatal("same error text on both sides should be equal")
	}
	right.ErrText = "different error"
	if same, diff := CompareOrdered(left, right); same || diff == nil {
		t.Fatal("different errors should be a diff")
	}
}

func TestNormalizeCellTemporal(t *testing.T) {
	a := normalizeCell("2024-01-02 03:04:05")
	b := normalizeCell(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC))
	if cellString(a) != cellString(b) {
		t.Fatalf("temporal normalisation differs: %q vs %q", cellString(a), cellString(b))
	}
}

func TestRenderReport(t *testing.T) {
	reports := []CaseReport{
		{Index: 1, SQL: "SELECT  1", Same: true, LeftMS: 1.5, RightMS: 2.5},
		{Index: 2, SQL: "SELECT 2", Same: false, Diff: &RowDiff{Row: 1, Col: 1, Left: "1", Right: "2"}, LeftMS: 3, RightMS: 4},
	}
	var b strings.Builder
	if err := RenderReport(&b, reports, 99); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"2 statements", "seed 99", "[01] SAME", "[02] DIFF", "1 same, 1 different"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
}
