// Package xlsx writes minimal, valid .xlsx (OOXML SpreadsheetML) workbooks
// using only the Go standard library. It deliberately avoids any third-party
// Excel dependency so the imex binary stays small. The feature set is tuned
// for sqlfuzz reports: multiple sheets, inline strings, numbers, a small
// palette of styles (header/title/success/failure), column widths, a frozen
// header row and an auto-filter range.
//
// It intentionally does not support formulas, charts, merged cells beyond the
// simple helper, or shared strings; inline strings keep the writer simple and
// are widely supported by Excel, LibreOffice and openpyxl.
package xlsx

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Style identifiers exposed for callers. They index into the cellXfs table in
// stylesXml below; keep the two in sync.
const (
	StyleDefault  = 0
	StyleTitle    = 1 // large bold blue title
	StyleSubtitle = 2 // small grey note line
	StyleHeader   = 3 // bold white on dark blue, centered, wrapped, bordered
	StyleCell     = 4 // bordered, centered
	StyleCellWrap = 5 // bordered, left aligned, wrapped (long text)
	StyleGreen    = 6 // bordered, centered, green fill (success / same)
	StyleRed      = 7 // bordered, centered, red fill (failure / diff)
	StyleTotal    = 8 // bordered, centered, bold (totals row)
	StyleNum3     = 9 // bordered, centered, numeric with three decimals + thousands separator
	// Right-aligned variants for numeric cells (accounting-style alignment).
	// They mirror the corresponding centered styles above but keep numbers
	// flush right; text/headers/boolean labels continue to use the centered or
	// left-aligned styles. Kept as separate trailing entries so existing style
	// indices are unchanged.
	StyleCellRight  = 10 // bordered, right aligned (plain numbers)
	StyleNum3Right  = 11 // bordered, right aligned, three decimals + thousands separator
	StyleGreenRight = 12 // bordered, right aligned, green fill (same / success numbers)
	StyleRedRight   = 13 // bordered, right aligned, red fill (diff / failure numbers)
	StyleTotalRight = 14 // bordered, right aligned, bold (totals row numbers)
	StyleNum2Right  = 15 // bordered, right aligned, numeric with exactly two decimals (ratios)
)

// Cell is one spreadsheet cell. Value may be a string (written as an inline
// string), any signed/unsigned int, a float, or nil (an empty cell). Style is
// one of the Style* constants above.
type Cell struct {
	Value interface{}
	Style int
}

// Sheet is one worksheet. Rows are indexed from row 1. ColWidths, when set,
// gives the width of columns 1..N. FreezeRow freezes the first N rows (0 = no
// freeze). AutoFilter is an optional range reference such as "A4:P14".
type Sheet struct {
	Name       string
	Rows       [][]Cell
	ColWidths  []float64
	FreezeRow  int
	AutoFilter string
}

// Write writes a workbook to path, creating parent directories as needed.
func Write(path string, sheets []Sheet) error {
	if len(sheets) == 0 {
		return fmt.Errorf("xlsx: no sheets to write")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("xlsx: create dir: %w", err)
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("xlsx: create %s: %w", path, err)
	}
	zw := zip.NewWriter(f)
	write := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, content)
		return err
	}

	// [Content_Types].xml must list an override for every part.
	var ct strings.Builder
	ct.WriteString(xmlHeader)
	ct.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	ct.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
	ct.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
	ct.WriteString(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
	ct.WriteString(`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)
	for i := range sheets {
		fmt.Fprintf(&ct, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i+1)
	}
	ct.WriteString(`</Types>`)
	if err := write("[Content_Types].xml", ct.String()); err != nil {
		return zwClose(zw, f, err)
	}

	if err := write("_rels/.rels", xmlHeader+`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`); err != nil {
		return zwClose(zw, f, err)
	}

	// workbook.xml + its relationship file. rId1..rIdN are sheets, last is styles.
	var wb strings.Builder
	wb.WriteString(xmlHeader)
	wb.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)
	for i, s := range sheets {
		fmt.Fprintf(&wb, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, esc(s.Name), i+1, i+1)
	}
	wb.WriteString(`</sheets></workbook>`)
	if err := write("xl/workbook.xml", wb.String()); err != nil {
		return zwClose(zw, f, err)
	}

	var rels strings.Builder
	rels.WriteString(xmlHeader)
	rels.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := range sheets {
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i+1, i+1)
	}
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, len(sheets)+1)
	rels.WriteString(`</Relationships>`)
	if err := write("xl/_rels/workbook.xml.rels", rels.String()); err != nil {
		return zwClose(zw, f, err)
	}

	if err := write("xl/styles.xml", stylesXml); err != nil {
		return zwClose(zw, f, err)
	}
	for i, s := range sheets {
		if err := write(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1), sheetXml(s)); err != nil {
			return zwClose(zw, f, err)
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return fmt.Errorf("xlsx: close zip: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("xlsx: close file: %w", err)
	}
	return nil
}

func zwClose(zw *zip.Writer, f *os.File, cause error) error {
	zw.Close()
	f.Close()
	return cause
}

const xmlHeader = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

func sheetXml(s Sheet) string {
	// Determine the used range for the dimension reference.
	maxCol := 0
	for _, row := range s.Rows {
		if len(row) > maxCol {
			maxCol = len(row)
		}
	}
	maxRow := len(s.Rows)
	var b strings.Builder
	b.WriteString(xmlHeader)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if maxCol > 0 && maxRow > 0 {
		fmt.Fprintf(&b, `<dimension ref="A1:%s%d"/>`, colName(maxCol), maxRow)
	} else {
		b.WriteString(`<dimension ref="A1"/>`)
	}
	if s.FreezeRow > 0 {
		// Freeze the first FreezeRow rows; the visible area starts below them.
		fmt.Fprintf(&b, `<sheetViews><sheetView workbookViewId="0"><pane ySplit="%d" topLeftCell="A%d" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`, s.FreezeRow, s.FreezeRow+1)
	} else {
		b.WriteString(`<sheetViews><sheetView workbookViewId="0"/></sheetViews>`)
	}
	b.WriteString(`<sheetFormatPr defaultRowHeight="15"/>`)
	if len(s.ColWidths) > 0 {
		b.WriteString(`<cols>`)
		for i, w := range s.ColWidths {
			fmt.Fprintf(&b, `<col min="%d" max="%d" width="%s" customWidth="1"/>`, i+1, i+1, strconv.FormatFloat(w, 'f', -1, 64))
		}
		b.WriteString(`</cols>`)
	}
	b.WriteString(`<sheetData>`)
	for ri, row := range s.Rows {
		fmt.Fprintf(&b, `<row r="%d">`, ri+1)
		for ci, c := range row {
			b.WriteString(cellXml(colName(ci+1)+strconv.Itoa(ri+1), c))
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)
	if s.AutoFilter != "" {
		fmt.Fprintf(&b, `<autoFilter ref="%s"/>`, esc(s.AutoFilter))
	}
	b.WriteString(`</worksheet>`)
	return b.String()
}

func cellXml(ref string, c Cell) string {
	styleAttr := ""
	if c.Style != StyleDefault {
		styleAttr = fmt.Sprintf(` s="%d"`, c.Style)
	}
	switch v := c.Value.(type) {
	case nil:
		return fmt.Sprintf(`<c r="%s"%s/>`, ref, styleAttr)
	case string:
		if v == "" {
			return fmt.Sprintf(`<c r="%s"%s/>`, ref, styleAttr)
		}
		return fmt.Sprintf(`<c r="%s"%s t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, styleAttr, esc(v))
	case bool:
		if v {
			return fmt.Sprintf(`<c r="%s"%s t="inlineStr"><is><t>true</t></is></c>`, ref, styleAttr)
		}
		return fmt.Sprintf(`<c r="%s"%s t="inlineStr"><is><t>false</t></is></c>`, ref, styleAttr)
	case int:
		return numCell(ref, styleAttr, int64(v))
	case int64:
		return numCell(ref, styleAttr, v)
	case int32:
		return numCell(ref, styleAttr, int64(v))
	case float64:
		return fmt.Sprintf(`<c r="%s"%s><v>%s</v></c>`, ref, styleAttr, strconv.FormatFloat(v, 'f', -1, 64))
	case float32:
		return fmt.Sprintf(`<c r="%s"%s><v>%s</v></c>`, ref, styleAttr, strconv.FormatFloat(float64(v), 'f', -1, 32))
	default:
		// Fall back to the value's string form as an inline string.
		return fmt.Sprintf(`<c r="%s"%s t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, styleAttr, esc(fmt.Sprint(v)))
	}
}

func numCell(ref, styleAttr string, v int64) string {
	return fmt.Sprintf(`<c r="%s"%s><v>%d</v></c>`, ref, styleAttr, v)
}

func colName(n int) string {
	// n is 1-based.
	var b strings.Builder
	for n > 0 {
		n--
		b.WriteByte(byte('A' + n%26))
		n /= 26
	}
	s := b.String()
	// Reverse.
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

func esc(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	s = strings.ReplaceAll(s, "'", "&apos;")
	return s
}

const stylesXml = xmlHeader + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<numFmts count="2"><numFmt numFmtId="164" formatCode="#,##0.000"/><numFmt numFmtId="165" formatCode="0.00"/></numFmts>` +
	`<fonts count="5">` +
	`<font><sz val="11"/><color theme="1"/><name val="Calibri"/><family val="2"/></font>` + // 0 default
	`<font><b/><sz val="14"/><color rgb="FF1F4E78"/><name val="Calibri"/><family val="2"/></font>` + // 1 title
	`<font><sz val="9"/><color rgb="FF666666"/><name val="Calibri"/><family val="2"/></font>` + // 2 subtitle
	`<font><b/><sz val="10"/><color rgb="FFFFFFFF"/><name val="Calibri"/><family val="2"/></font>` + // 3 header (white)
	`<font><b/><sz val="10"/><color theme="1"/><name val="Calibri"/><family val="2"/></font>` + // 4 bold
	`</fonts>` +
	`<fills count="5">` +
	`<fill><patternFill patternType="none"/></fill>` +
	`<fill><patternFill patternType="gray125"/></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FF1F4E78"/><bgColor indexed="64"/></patternFill></fill>` + // 2 blue
	`<fill><patternFill patternType="solid"><fgColor rgb="FFC6EFCE"/><bgColor indexed="64"/></patternFill></fill>` + // 3 green
	`<fill><patternFill patternType="solid"><fgColor rgb="FFFFC7CE"/><bgColor indexed="64"/></patternFill></fill>` + // 4 red
	`</fills>` +
	`<borders count="2">` +
	`<border><left/><right/><top/><bottom/><diagonal/></border>` +
	`<border><left style="thin"><color rgb="FFBBBBBB"/></left><right style="thin"><color rgb="FFBBBBBB"/></right><top style="thin"><color rgb="FFBBBBBB"/></top><bottom style="thin"><color rgb="FFBBBBBB"/></bottom><diagonal/></border>` +
	`</borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="16">` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` + // 0 default
	`<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyAlignment="1"><alignment horizontal="left" vertical="center"/></xf>` + // 1 title
	`<xf numFmtId="0" fontId="2" fillId="0" borderId="0" xfId="0" applyAlignment="1"><alignment horizontal="left" vertical="center"/></xf>` + // 2 subtitle
	`<xf numFmtId="0" fontId="3" fillId="2" borderId="1" xfId="0" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center" wrapText="1"/></xf>` + // 3 header
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` + // 4 cell
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1" applyAlignment="1"><alignment horizontal="left" vertical="center" wrapText="1"/></xf>` + // 5 cell wrap
	`<xf numFmtId="0" fontId="0" fillId="3" borderId="1" xfId="0" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` + // 6 green
	`<xf numFmtId="0" fontId="0" fillId="4" borderId="1" xfId="0" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` + // 7 red
	`<xf numFmtId="0" fontId="4" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` + // 8 total
	`<xf numFmtId="164" fontId="0" fillId="0" borderId="1" xfId="0" applyNumberFormat="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` + // 9 num3 (#,##0.000)
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 10 cell right
	`<xf numFmtId="164" fontId="0" fillId="0" borderId="1" xfId="0" applyNumberFormat="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 11 num3 right (#,##0.000)
	`<xf numFmtId="0" fontId="0" fillId="3" borderId="1" xfId="0" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 12 green right
	`<xf numFmtId="0" fontId="0" fillId="4" borderId="1" xfId="0" applyFill="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 13 red right
	`<xf numFmtId="0" fontId="4" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 14 total right
	`<xf numFmtId="165" fontId="0" fillId="0" borderId="1" xfId="0" applyNumberFormat="1" applyBorder="1" applyAlignment="1"><alignment horizontal="right" vertical="center"/></xf>` + // 15 num2 right (0.00)
	`</cellXfs>` +
	`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
	`</styleSheet>`
