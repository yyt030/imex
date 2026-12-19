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
