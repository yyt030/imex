package xlsx

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteStructure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "out.xlsx")
	sheets := []Sheet{
		{
			Name: "总览",
			Rows: [][]Cell{
				{{Value: "标题 & <测试>", Style: StyleTitle}},
				{{Value: "注：A&B", Style: StyleSubtitle}},
				nil,
				{{Value: "名称", Style: StyleHeader}, {Value: "数量", Style: StyleHeader}, {Value: "判定", Style: StyleHeader}},
				{{Value: "abc", Style: StyleCellWrap}, {Value: 42, Style: StyleCell}, {Value: "是", Style: StyleGreen}},
				{{Value: "def", Style: StyleCellWrap}, {Value: 3.5, Style: StyleCell}, {Value: "否", Style: StyleRed}},
				{{Value: "合计", Style: StyleTotal}, {Value: 45, Style: StyleTotal}},
			},
			ColWidths:  []float64{20, 10, 10},
			FreezeRow:  4,
			AutoFilter: "A4:C6",
		},
		{Name: "第二页", Rows: [][]Cell{{{Value: "hello", Style: StyleHeader}}}},
	}
	if err := Write(path, sheets); err != nil {
		t.Fatal(err)
	}
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open xlsx as zip: %v", err)
	}
	defer r.Close()

	want := map[string]bool{
		"[Content_Types].xml":        false,
		"_rels/.rels":                false,
		"xl/workbook.xml":            false,
		"xl/_rels/workbook.xml.rels": false,
		"xl/styles.xml":              false,
		"xl/worksheets/sheet1.xml":   false,
		"xl/worksheets/sheet2.xml":   false,
	}
	for _, f := range r.File {
		if _, ok := want[f.Name]; ok {
			want[f.Name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("missing part %s", name)
		}
	}

	read := func(name string) string {
		for _, f := range r.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				defer rc.Close()
				b, _ := io.ReadAll(rc)
				return string(b)
			}
		}
		t.Fatalf("part %s not found", name)
		return ""
	}

	s1 := read("xl/worksheets/sheet1.xml")
	for _, frag := range []string{
		`xmlns=`, `<dimension ref="A1:C7"/>`, `<pane ySplit="4"`,
		`<autoFilter ref="A4:C6"/>`, `标题 &amp; &lt;测试&gt;`, `t="inlineStr"`,
		`<v>42</v>`, `<v>3.5</v>`, `s="3"`, `s="6"`, `s="7"`,
	} {
		if !strings.Contains(s1, frag) {
			t.Errorf("sheet1 missing %q", frag)
		}
	}
	wb := read("xl/workbook.xml")
	if !strings.Contains(wb, `name="总览"`) || !strings.Contains(wb, `name="第二页"`) {
		t.Errorf("workbook missing sheet names: %s", wb)
	}
	ct := read("[Content_Types].xml")
	if !strings.Contains(ct, "sheet2.xml") {
		t.Errorf("content types missing sheet2 override")
	}
}

func TestWriteNoSheets(t *testing.T) {
	if err := Write(filepath.Join(t.TempDir(), "x.xlsx"), nil); err == nil {
		t.Fatal("expected error for empty sheets")
	}
}

func TestColName(t *testing.T) {
	cases := map[int]string{1: "A", 2: "B", 26: "Z", 27: "AA", 28: "AB", 702: "ZZ", 703: "AAA"}
	for n, want := range cases {
		if got := colName(n); got != want {
			t.Errorf("colName(%d) = %s, want %s", n, got, want)
		}
	}
}

func TestEsc(t *testing.T) {
	got := esc(`a&b<c>d"e'f`)
	want := "a&amp;b&lt;c&gt;d&quot;e&apos;f"
	if got != want {
		t.Errorf("esc = %q, want %q", got, want)
	}
}

func TestWriteFileExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.xlsx")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []Sheet{{Name: "S", Rows: [][]Cell{{{Value: "x"}}}}}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if fi.Size() < 100 {
		t.Errorf("output too small: %d", fi.Size())
	}
}

// TestRightAlignedStyles verifies the numeric right-aligned style variants
// keep their formatting (thousands separator, fills, bold) while flushing
// numbers right. Indices 10-14 must carry horizontal="right" and the num3
// variants must keep numFmtId 164. This locks the accounting-style alignment
// used by the sqlfuzz report's numeric cells.
func TestRightAlignedStyles(t *testing.T) {
	styles := stylesXml
	// All five right-aligned xfs must specify horizontal="right".
	for _, idx := range []int{10, 11, 12, 13, 14} {
		xf := xfAt(t, styles, idx)
		if !strings.Contains(xf, `horizontal="right"`) {
			t.Errorf("style %d not right-aligned: %s", idx, xf)
		}
	}
	// num3 variants (11) must keep the #,##0.000 number format.
	if xf := xfAt(t, styles, 11); !strings.Contains(xf, `numFmtId="164"`) {
		t.Errorf("StyleNum3Right lost numFmtId 164: %s", xf)
	}
	// Green/red right variants must keep their fills (3/4); total right keeps bold font 4.
	if xf := xfAt(t, styles, 12); !strings.Contains(xf, `fillId="3"`) {
		t.Errorf("StyleGreenRight lost green fill: %s", xf)
	}
	if xf := xfAt(t, styles, 13); !strings.Contains(xf, `fillId="4"`) {
		t.Errorf("StyleRedRight lost red fill: %s", xf)
	}
	if xf := xfAt(t, styles, 14); !strings.Contains(xf, `fontId="4"`) {
		t.Errorf("StyleTotalRight lost bold font: %s", xf)
	}
	if !strings.Contains(styles, `<cellXfs count="16">`) {
		t.Errorf("cellXfs count not bumped to 16")
	}
	// StyleNum2Right (15) must be right-aligned with the 0.00 number format.
	if xf := xfAt(t, styles, 15); !strings.Contains(xf, `horizontal="right"`) || !strings.Contains(xf, `numFmtId="165"`) {
		t.Errorf("StyleNum2Right lost right alignment or 0.00 format: %s", xf)
	}
	if !strings.Contains(styles, `numFmtId="165" formatCode="0.00"`) {
		t.Errorf("numFmt 165 (0.00) not declared")
	}
	// Constants must match the xf indices.
	for _, c := range []struct {
		name string
		got  int
		want int
	}{
		{"StyleCellRight", StyleCellRight, 10},
		{"StyleNum3Right", StyleNum3Right, 11},
		{"StyleGreenRight", StyleGreenRight, 12},
		{"StyleRedRight", StyleRedRight, 13},
		{"StyleTotalRight", StyleTotalRight, 14},
		{"StyleNum2Right", StyleNum2Right, 15},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

// xfAt extracts the idx-th <xf .../> element inside <cellXfs> (idx 0-based).
func xfAt(t *testing.T, styles string, idx int) string {
	t.Helper()
	start := strings.Index(styles, `<cellXfs`)
	if start < 0 {
		t.Fatal("no cellXfs")
	}
	body := styles[start:]
	count := 0
	for {
		a := strings.Index(body, `<xf `)
		if a < 0 {
			break
		}
		b := strings.Index(body[a:], `/>`)
		if b < 0 {
			break
		}
		xf := body[a : a+b+2]
		if count == idx {
			return xf
		}
		count++
		body = body[a+b+2:]
	}
	t.Fatalf("xf index %d not found", idx)
	return ""
}
