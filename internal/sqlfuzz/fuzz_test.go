package sqlfuzz

import (
	"strings"
	"testing"
	"time"
)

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
