package export

import (
	"bytes"
	"database/sql"
	"math"

	"github.com/imex/internal/common"
	"strings"
	"testing"
	"time"

	"github.com/imex/internal/config"
)

func TestDelWriter_WriteHeader(t *testing.T) {
	tests := []struct {
		name      string
		columns   []string
		writeCols bool
		expected  string
	}{
		{
			name:      "write column names",
			columns:   []string{"id", "name", "email"},
			writeCols: true,
			expected:  "\"id\",\"name\",\"email\"\n",
		},
		{
			name:      "skip column names",
			columns:   []string{"id", "name", "email"},
			writeCols: false,
			expected:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			mod := &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			}
			writer := NewDelWriter(&buf, mod, tt.writeCols, nil)

			err := writer.WriteHeader(tt.columns)
			if err != nil {
				t.Errorf("WriteHeader() error = %v", err)
				return
			}
			writer.WriteFooter()

			if buf.String() != tt.expected {
				t.Errorf("WriteHeader() = %q, want %q", buf.String(), tt.expected)
			}
		})
	}
}

func TestDelWriter_WriteRow(t *testing.T) {
	tests := []struct {
		name     string
		values   []interface{}
		mod      *config.DelModifier
		expected string
	}{
		{
			name:   "string values with default delimiters",
			values: []interface{}{"Alice", "Bob", "Charlie"},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: "\"Alice\",\"Bob\",\"Charlie\"\n",
		},
		{
			name:   "mixed types",
			values: []interface{}{1, "Alice", 3.14, nil, true},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: "1,\"Alice\",3.14,,1\n",
		},
		{
			name:   "custom delimiters",
			values: []interface{}{"Alice", "Bob"},
			mod: &config.DelModifier{
				CharDel: `'`,
				ColDel:  "|",
				RowDel:  "\r\n",
				Escape:  `'`,
			},
			expected: "'Alice'|'Bob'\r\n",
		},
		{
			name:   "no char delimiter",
			values: []interface{}{"Alice", "Bob"},
			mod: &config.DelModifier{
				CharDel: "",
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: "Alice,Bob\n",
		},
		{
			name:   "NULL values",
			values: []interface{}{nil, "test", nil},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: ",\"test\",\n",
		},
		{
			name:   "escape double quotes",
			values: []interface{}{`Alice "The Great"`},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: "\"Alice \"\"The Great\"\"\"\n",
		},
		{
			name:   "time value",
			values: []interface{}{time.Date(2026, 1, 15, 10, 30, 45, 0, time.UTC)},
			mod: &config.DelModifier{
				CharDel:      `"`,
				ColDel:       ",",
				RowDel:       "\n",
				Escape:       `"`,
				TimestampFmt: "yyyy-MM-dd HH:mm:ss",
			},
			expected: "\"2026-01-15 10:30:45\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := NewDelWriter(&buf, tt.mod, false, nil)

			err := writer.WriteRow(tt.values)
			if err != nil {
				t.Errorf("WriteRow() error = %v", err)
				return
			}
			writer.Flush()

			if buf.String() != tt.expected {
				t.Errorf("WriteRow() = %q, want %q", buf.String(), tt.expected)
			}
		})
	}
}

func TestDelWriter_FormatFloat(t *testing.T) {
	tests := []struct {
		name     string
		value    float64
		expected string
	}{
		{
			name:     "positive float",
			value:    3.14159,
			expected: "3.14159",
		},
		{
			name:     "negative float",
			value:    -0.5,
			expected: "-0.5",
		},
		{
			name:     "integer float",
			value:    42.0,
			expected: "42",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			mod := &config.DelModifier{}
			writer := NewDelWriter(&buf, mod, false, nil)

			writer.formatFloat(tt.value)
			writer.bw.Flush()
			result := buf.String()
			if result != tt.expected {
				t.Errorf("formatFloat() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestConvertTimeFormat(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "standard timestamp format",
			input:    "yyyy-MM-dd HH:mm:ss",
			expected: "2006-01-02 15:04:05",
		},
		{
			name:     "date only",
			input:    "yyyy-MM-dd",
			expected: "2006-01-02",
		},
		{
			name:     "time only",
			input:    "HH:mm:ss",
			expected: "15:04:05",
		},
		{
			name:     "custom format with slashes",
			input:    "yyyy/MM/dd HH:mm:ss",
			expected: "2006/01/02 15:04:05",
		},
		{
			name:     "short year format",
			input:    "yy-MM-dd",
			expected: "06-01-02",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertTimeFormat(tt.input)
			if result != tt.expected {
				t.Errorf("convertTimeFormat() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestDelWriter_EscapeHandling(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		mod      *config.DelModifier
		expected string
	}{
		{
			name:  "double-write escape (default)",
			input: `test "quoted" value`,
			mod: &config.DelModifier{
				CharDel: `"`,
				Escape:  `"`,
			},
			expected: `"test ""quoted"" value"`,
		},
		{
			name:  "backslash escape",
			input: `test "quoted" value`,
			mod: &config.DelModifier{
				CharDel: `"`,
				Escape:  `\`,
			},
			expected: `"test \"quoted\" value"`,
		},
		{
			name:  "empty escape (no escaping)",
			input: `test "quoted" value`,
			mod: &config.DelModifier{
				CharDel: `"`,
				Escape:  "",
			},
			expected: `"test "quoted" value"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := NewDelWriter(&buf, tt.mod, false, nil)

			writer.formatString(tt.input)
			writer.bw.Flush()
			result := buf.String()
			if result != tt.expected {
				t.Errorf("formatString() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestDelWriter_MultiByteDelimiters(t *testing.T) {
	tests := []struct {
		name     string
		values   []interface{}
		mod      *config.DelModifier
		expected string
	}{
		{
			name:   "multi-byte column delimiter",
			values: []interface{}{"Alice", "Bob"},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  "||",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected: "\"Alice\"||\"Bob\"\n",
		},
		{
			name:   "multi-byte row delimiter",
			values: []interface{}{"Alice", "Bob"},
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\r\n",
				Escape:  `"`,
			},
			expected: "\"Alice\",\"Bob\"\r\n",
		},
		{
			name:   "complex multi-byte delimiters",
			values: []interface{}{"Alice", "Bob"},
			mod: &config.DelModifier{
				CharDel: `<<<`,
				ColDel:  ":::",
				RowDel:  ">>>END>>>\n",
				Escape:  `<<<`,
			},
			expected: "<<<Alice<<<:::<<<Bob<<<>>>END>>>\n",
		},
		{
			name:   "multi-byte char delimiter escaped with backslash",
			values: []interface{}{"a||b", `c\d`},
			mod: &config.DelModifier{
				CharDel: "||",
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `\`,
			},
			expected: "||a\\||b||,||c\\\\d||\n",
		},
		{
			name:   "multi-byte escape sequence escapes itself",
			values: []interface{}{"a||b", "c!!d"},
			mod: &config.DelModifier{
				CharDel: "||",
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  "!!",
			},
			expected: "||a!!||b||,||c!!!!d||\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := NewDelWriter(&buf, tt.mod, false, nil)

			err := writer.WriteRow(tt.values)
			if err != nil {
				t.Errorf("WriteRow() error = %v", err)
				return
			}
			writer.Flush()

			if buf.String() != tt.expected {
				t.Errorf("WriteRow() = %q, want %q", buf.String(), tt.expected)
			}
		})
	}
}

func TestDelWriter_RawRowWithKinds(t *testing.T) {
	tests := []struct {
		name     string
		kinds    []common.ColumnKind
		mod      *config.DelModifier
		values   []sql.RawBytes
		expected string
	}{
		{
			name:  "number written bare",
			kinds: []common.ColumnKind{common.KindNumber},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			values:   []sql.RawBytes{sql.RawBytes("1234.56")},
			expected: "1234.56\n",
		},
		{
			name:  "date reformat",
			kinds: []common.ColumnKind{common.KindDate},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				DateFmt: "yyyy/MM/dd",
			},
			values:   []sql.RawBytes{sql.RawBytes("2026-03-15")},
			expected: "\"2026/03/15\"\n",
		},
		{
			name:  "date default unchanged",
			kinds: []common.ColumnKind{common.KindDate},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				DateFmt: "yyyy-MM-dd",
			},
			values:   []sql.RawBytes{sql.RawBytes("2026-03-15")},
			expected: "\"2026-03-15\"\n",
		},
		{
			name:  "timestamp reformat",
			kinds: []common.ColumnKind{common.KindTimestamp},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				TimestampFmt: "yyyy/MM/dd HH:mm:ss",
			},
			values:   []sql.RawBytes{sql.RawBytes("2026-03-15 10:30:00")},
			expected: "\"2026/03/15 10:30:00\"\n",
		},
		{
			name:  "unparseable timestamp passthrough",
			kinds: []common.ColumnKind{common.KindTimestamp},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				TimestampFmt: "yyyy/MM/dd HH:mm:ss",
			},
			values:   []sql.RawBytes{sql.RawBytes("0000-00-00 00:00:00")},
			expected: "\"0000-00-00 00:00:00\"\n",
		},
		{
			name:  "time and year passthrough unmodified",
			kinds: []common.ColumnKind{common.KindTime, common.KindYear},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				TimestampFmt: "yyyy/MM/dd HH:mm:ss", DateFmt: "yyyy/MM/dd",
			},
			values:   []sql.RawBytes{sql.RawBytes("838:59:59"), sql.RawBytes("0000")},
			expected: "\"838:59:59\",\"0000\"\n",
		},
		{
			name:  "blob stays quoted text (legacy safe)",
			kinds: []common.ColumnKind{common.KindUnknown},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			values:   []sql.RawBytes{[]byte("bin\x00data")},
			expected: "\"bin\x00data\"\n",
		},
		{
			name:  "nil kinds keeps numbers conservative quoted",
			kinds: nil,
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			values:   []sql.RawBytes{sql.RawBytes("1234.56")},
			expected: "\"1234.56\"\n",
		},
		{
			name:  "mixed row honors per-column kinds",
			kinds: []common.ColumnKind{common.KindNumber, common.KindDate, common.KindUnknown},
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				DateFmt: "yyyy/MM/dd",
			},
			values:   []sql.RawBytes{sql.RawBytes("1.5"), sql.RawBytes("2026-01-31"), nil},
			expected: "1.5,\"2026/01/31\",\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := NewDelWriter(&buf, tt.mod, false, tt.kinds)
			if err := writer.WriteRawRow(tt.values); err != nil {
				t.Fatalf("WriteRawRow() error = %v", err)
			}
			writer.Flush()
			if buf.String() != tt.expected {
				t.Errorf("WriteRawRow() = %q, want %q", buf.String(), tt.expected)
			}
		})
	}
}

func TestDelWriter_BinaryHexEncoding(t *testing.T) {
	tests := []struct {
		name     string
		flags    []bool
		hexBlob  bool
		values   []sql.RawBytes
		expected string
	}{
		{
			name:     "hex enabled non-empty binary",
			flags:    []bool{true},
			hexBlob:  true,
			values:   []sql.RawBytes{sql.RawBytes([]byte{0xCA, 0xFE})},
			expected: "0xcafe\n",
		},
		{
			name:     "hex enabled empty binary writes 0x",
			flags:    []bool{true},
			hexBlob:  true,
			values:   []sql.RawBytes{sql.RawBytes([]byte{})},
			expected: "0x\n",
		},
		{
			name:     "hex enabled NULL writes empty",
			flags:    []bool{true},
			hexBlob:  true,
			values:   []sql.RawBytes{nil},
			expected: "\n",
		},
		{
			name:     "hex disabled passthrough",
			flags:    []bool{true},
			hexBlob:  false,
			values:   []sql.RawBytes{sql.RawBytes("raw")},
			expected: "\"raw\"\n",
		},
		{
			name:     "mixed binary and text columns",
			flags:    []bool{false, true, false},
			hexBlob:  true,
			values:   []sql.RawBytes{sql.RawBytes("a"), sql.RawBytes([]byte{0x01, 0x02}), sql.RawBytes("b")},
			expected: "\"a\",0x0102,\"b\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
			w := NewDelWriter(&buf, mod, false, nil)
			w.SetBinaryFormat(tt.flags, tt.hexBlob)
			if err := w.WriteRawRow(tt.values); err != nil {
				t.Fatalf("WriteRawRow() error = %v", err)
			}
			w.Flush()
			if buf.String() != tt.expected {
				t.Errorf("WriteRawRow() = %q, want %q", buf.String(), tt.expected)
			}
		})
	}
}

func TestDelWriter_NumericWireTextUnchanged(t *testing.T) {
	var buf bytes.Buffer
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	w := NewDelWriter(&buf, mod, false, []common.ColumnKind{common.KindNumber})
	w.WriteRawRow([]sql.RawBytes{sql.RawBytes("1234.56")})
	w.Flush()
	if buf.String() != "1234.56\n" {
		t.Errorf("numeric wire text should be bare: got %q", buf.String())
	}
}

func TestHexBlobForCharset(t *testing.T) {
	tests := []struct {
		charset string
		want    bool
	}{
		{"utf8mb4", false},
		{"utf8", false},
		{"UTF8MB4", false},
		{"UTF8", false},
		{"gbk", true},
		{"gb18030", true},
		{"latin1", true},
		{"ascii", true},
	}
	for _, tt := range tests {
		if got := config.HexBlobForCharset(tt.charset); got != tt.want {
			t.Errorf("HexBlobForCharset(%q) = %v, want %v", tt.charset, got, tt.want)
		}
	}
}

// TestBlobEncodingMatchesFormerFlagPair pins the migration itself: every legal
// --hex-blob / --no-hex-blob combination maps to one three-way value that
// effectiveHexBlob resolves identically. The old pair was mutually exclusive,
// so the (true, true) combination is skipped. This is the byte-for-byte
// equivalence the DEL/SQL writers rely on — the option's spelling changed, the
// file did not.
func TestBlobEncodingMatchesFormerFlagPair(t *testing.T) {
	for _, charset := range []string{"utf8mb4", "gbk", "latin1"} {
		for _, oldHex := range []bool{false, true} {
			for _, oldRaw := range []bool{false, true} {
				if oldHex && oldRaw {
					continue
				}
				old := oldHex || (!oldRaw && config.HexBlobForCharset(charset))
				enc := "auto"
				if oldHex {
					enc = "hex"
				} else if oldRaw {
					enc = "raw"
				}
				cfg := config.NewExportConfig()
				cfg.BlobEncoding, cfg.DefaultCharset = enc, charset
				if got := effectiveHexBlob(cfg); got != old {
					t.Errorf("charset=%q old(hex=%v,raw=%v)=%v but --blob-encoding %s resolved %v",
						charset, oldHex, oldRaw, old, enc, got)
				}
			}
		}
	}
}

func TestDelWriter_EmptyEscapeRejectsDelimiters(t *testing.T) {
	base := func() *config.DelModifier {
		return &config.DelModifier{
			CharDel: `"`,
			ColDel:  ",",
			RowDel:  "\n",
			Escape:  "",
		}
	}

	t.Run("character delimiter in value", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, base(), false, nil)
		err := w.WriteRow([]interface{}{"ok", `bad "quote"`})
		if err == nil {
			t.Fatal("WriteRow() succeeded, want error")
		}
		if !strings.Contains(err.Error(), "column 2") || !strings.Contains(err.Error(), "character delimiter") {
			t.Errorf("error = %v, want column 2 / character delimiter", err)
		}
		if buf.Len() != 0 {
			t.Errorf("output was buffered despite the error: %q", buf.String())
		}
	})

	t.Run("no char delimiter, column delimiter in value", func(t *testing.T) {
		mod := base()
		mod.CharDel = ""
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod, false, nil)
		err := w.WriteRow([]interface{}{"a,b"})
		if err == nil || !strings.Contains(err.Error(), "column delimiter") {
			t.Fatalf("WriteRow() error = %v, want column delimiter error", err)
		}
	})

	t.Run("empty char delimiter, row delimiter in value", func(t *testing.T) {
		mod := base()
		mod.CharDel = ""
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod, false, nil)
		err := w.WriteRow([]interface{}{"line1\nline2"})
		if err == nil || !strings.Contains(err.Error(), "row delimiter") {
			t.Fatalf("WriteRow() error = %v, want row delimiter error", err)
		}
	})

	t.Run("delimiters outside quoted field are allowed", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, base(), false, nil)
		// With quoting in effect a comma and newline inside the field are safe.
		if err := w.WriteRow([]interface{}{"a,b\nc"}); err != nil {
			t.Fatalf("WriteRow() error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), "\"a,b\nc\"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})

	t.Run("raw bytes validated", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, base(), false, nil)
		err := w.WriteRawRow([]sql.RawBytes{[]byte("a"), []byte(`b"c`)})
		if err == nil || !strings.Contains(err.Error(), "column 2") {
			t.Fatalf("WriteRawRow() error = %v, want column 2 error", err)
		}
		if buf.Len() != 0 {
			t.Errorf("output was buffered despite the error: %q", buf.String())
		}
	})

	t.Run("hex blob binary may contain delimiters", func(t *testing.T) {
		var buf bytes.Buffer
		mod := base()
		w := NewDelWriter(&buf, mod, false, nil)
		w.SetBinaryFormat([]bool{false, true}, true)
		if err := w.WriteRawRow([]sql.RawBytes{[]byte("x"), []byte(`y"z`)}); err != nil {
			t.Fatalf("WriteRawRow() error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), `"x",0x79227a`+"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})

	t.Run("escaping enabled keeps the quote", func(t *testing.T) {
		mod := base()
		mod.Escape = `"`
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod, false, nil)
		if err := w.WriteRow([]interface{}{`a"b`}); err != nil {
			t.Fatalf("WriteRow() error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), "\"a\"\"b\"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})
}

// The reader only honours escapes inside quoted fields, so with an empty
// --char-del every field is written verbatim even when escaping is still
// enabled. A delimiter inside such a bare field silently produced an
// unparseable file; it must be rejected like --no-escape does, and the message
// has to name --char-del — the only flag that can undo it now that
// --no-char-del is gone.
func TestDelWriter_EmptyCharDelRejectsDelimiters(t *testing.T) {
	bare := func() *config.DelModifier {
		return &config.DelModifier{
			CharDel: "",
			ColDel:  "\t",
			RowDel:  "\n",
			Escape:  `\`,
		}
	}

	t.Run("column delimiter in bare field", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, bare(), false, nil)
		err := w.WriteRow([]interface{}{"a\tb"})
		if err == nil || !strings.Contains(err.Error(), "column delimiter") {
			t.Fatalf("error = %v, want column delimiter error", err)
		}
		if !strings.Contains(err.Error(), "--char-del") || strings.Contains(err.Error(), "--no-char-del") {
			t.Errorf("error = %v, want it to name --char-del and never the removed --no-char-del", err)
		}
		if buf.Len() != 0 {
			t.Errorf("output was buffered despite the error: %q", buf.String())
		}
	})

	t.Run("row delimiter in bare field", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, bare(), false, nil)
		err := w.WriteRawRow([]sql.RawBytes{[]byte("line1\nline2")})
		if err == nil || !strings.Contains(err.Error(), "row delimiter") {
			t.Fatalf("WriteRawRow() error = %v, want row delimiter error", err)
		}
	})

	t.Run("other delimiters stay exportable", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, bare(), false, nil)
		if err := w.WriteRow([]interface{}{"a,b", "c|d\re"}); err != nil {
			t.Fatalf("WriteRow() error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), "a,b\tc|d\re\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})
}

func TestDelWriter_HeaderNotHexEncodedWithHexBlob(t *testing.T) {
	var buf bytes.Buffer
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	w := NewDelWriter(&buf, mod, true, []common.ColumnKind{common.KindUnknown, common.KindUnknown})
	w.SetBinaryFormat([]bool{false, true}, true)

	if err := w.WriteHeader([]string{"id", "vb"}); err != nil {
		t.Fatalf("WriteHeader() error = %v", err)
	}
	if err := w.WriteRawRow([]sql.RawBytes{[]byte("1"), []byte{0x76, 0x62}}); err != nil {
		t.Fatalf("WriteRawRow() error = %v", err)
	}
	w.Flush()

	// The header must keep the identifier; only the data row is hex-encoded.
	if got, want := buf.String(), "\"id\",\"vb\"\n\"1\",0x7662\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

// TestDelWriter_TypedQuotingDefault pins the default DEL layout introduced for
// "number bare, everything else quoted": a KindNumber value is written without
// --char-del, while strings, date/time families and identifiers in the header
// stay quoted. It also guards the header-over-numeric-column trap: a column name
// must never inherit its column's numeric kind and go bare.
func TestDelWriter_TypedQuotingDefault(t *testing.T) {
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	// kinds: number, string(KindUnknown), date, time, timestamp
	kinds := []common.ColumnKind{
		common.KindNumber, common.KindUnknown, common.KindDate,
		common.KindTime, common.KindTimestamp,
	}

	var buf bytes.Buffer
	w := NewDelWriter(&buf, mod, true, kinds)
	if err := w.WriteHeader([]string{"n", "s", "dt", "tm", "ts"}); err != nil {
		t.Fatalf("WriteHeader: %v", err)
	}
	if err := w.WriteRawRow([]sql.RawBytes{
		sql.RawBytes("-9223372036854775808"),
		sql.RawBytes("a,b"),
		sql.RawBytes("2026-03-15"),
		sql.RawBytes("838:59:59"),
		sql.RawBytes("2026-03-15 10:30:00"),
	}); err != nil {
		t.Fatalf("WriteRawRow: %v", err)
	}
	w.Flush()

	want := `"n","s","dt","tm","ts"` + "\n" +
		`-9223372036854775808,"a,b","2026-03-15","838:59:59","2026-03-15 10:30:00"` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("typed quoting default:\n got %q\nwant %q", got, want)
	}
}

// TestDelWriter_TypedQuotingNullAndEscapedString pairs with the above: a NULL
// numeric stays an unquoted empty field (binds NULL on import), while a string
// containing the character delimiter stays quoted with its escape intact.
func TestDelWriter_TypedQuotingNullAndEscapedString(t *testing.T) {
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	var buf bytes.Buffer
	w := NewDelWriter(&buf, mod, false, []common.ColumnKind{common.KindNumber, common.KindUnknown})
	if err := w.WriteRawRow([]sql.RawBytes{nil, sql.RawBytes(`say "hi"`)}); err != nil {
		t.Fatalf("WriteRawRow: %v", err)
	}
	w.Flush()
	want := `,"say ""hi"""` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("null + escaped string:\n got %q\nwant %q", got, want)
	}
}

// TestDelWriter_BareNumericRejectsSeparators pins the guard for the fields the
// writer sends bare even though a character delimiter is in use: a numeric column
// whose wire text contains --col-del (or --row-del) would split the record where
// the value did not, so the row is refused before anything is buffered. The
// quoted text columns around it stay untouched, because escaping protects them.
func TestDelWriter_BareNumericRejectsSeparators(t *testing.T) {
	kinds := []common.ColumnKind{common.KindNumber, common.KindUnknown}
	mod := func(colDel, rowDel string) *config.DelModifier {
		return &config.DelModifier{CharDel: `"`, ColDel: colDel, RowDel: rowDel, Escape: `"`}
	}

	t.Run("raw numeric containing the column delimiter", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod(".", "\n"), false, kinds)
		err := w.WriteRawRow([]sql.RawBytes{sql.RawBytes("123456.7890"), sql.RawBytes("safe")})
		if err == nil {
			t.Fatal("WriteRawRow() succeeded, want error")
		}
		for _, want := range []string{"--col-del", "column 1", "column delimiter"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to name %q", err, want)
			}
		}
		if buf.Len() != 0 {
			t.Errorf("output was buffered despite the error: %q", buf.String())
		}
	})

	t.Run("raw numeric containing the row delimiter", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod(",", "e"), false, kinds)
		err := w.WriteRawRow([]sql.RawBytes{sql.RawBytes("-1.7e+308"), sql.RawBytes("no exponent")})
		if err == nil || !strings.Contains(err.Error(), "--row-del") || !strings.Contains(err.Error(), "row delimiter") {
			t.Fatalf("WriteRawRow() error = %v, want a --row-del error", err)
		}
	})

	t.Run("quoted text may contain the separator", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod(".", "\n"), false, kinds)
		if err := w.WriteRawRow([]sql.RawBytes{sql.RawBytes("7"), sql.RawBytes("a.b")}); err != nil {
			t.Fatalf("WriteRawRow() error = %v, want none: the text column is quoted", err)
		}
		w.Flush()
		if got, want := buf.String(), "7.\"a.b\"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})

	t.Run("native numeric values are judged by what they format to", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod("-", "\n"), false, kinds)
		if err := w.WriteRow([]interface{}{int64(-5), "text"}); err == nil {
			t.Fatal("WriteRow() succeeded, want error")
		} else if !strings.Contains(err.Error(), "column 1") {
			t.Errorf("error = %v, want column 1", err)
		}
		if buf.Len() != 0 {
			t.Errorf("output was buffered despite the error: %q", buf.String())
		}
	})

	t.Run("non-finite float text is judged the same way", func(t *testing.T) {
		// pg float8 can hold NaN and Infinity, and formatFloat writes those
		// spellings verbatim — the letters are part of the numeric alphabet.
		for _, tc := range []struct {
			colDel string
			val    float64
		}{{"a", math.NaN()}, {"f", math.Inf(1)}, {"I", math.Inf(-1)}} {
			var buf bytes.Buffer
			w := NewDelWriter(&buf, mod(tc.colDel, "\n"), false, kinds)
			if err := w.WriteRow([]interface{}{tc.val, "text"}); err == nil {
				t.Errorf("col-del %q: WriteRow() succeeded, want error", tc.colDel)
			} else if !strings.Contains(err.Error(), "--col-del") {
				t.Errorf("col-del %q: error = %v, want it to name --col-del", tc.colDel, err)
			}
			if buf.Len() != 0 {
				t.Errorf("col-del %q: output was buffered: %q", tc.colDel, buf.String())
			}
		}
		// The same values with the default comma go out unremarked.
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod(",", "\n"), false, kinds)
		if err := w.WriteRow([]interface{}{math.NaN(), "text"}); err != nil {
			t.Fatalf("WriteRow() with default delimiters error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), "NaN,\"text\"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})

	t.Run("default delimiters stay on the fast path", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewDelWriter(&buf, mod(",", "\n"), false, kinds)
		if w.numRisk {
			t.Fatal("numRisk is set with the default delimiters, want the check skipped")
		}
		if err := w.WriteRawRow([]sql.RawBytes{sql.RawBytes("1e+308"), sql.RawBytes("a,b")}); err != nil {
			t.Fatalf("WriteRawRow() error = %v", err)
		}
		w.Flush()
		if got, want := buf.String(), "1e+308,\"a,b\"\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})
}

// refWriteEscapedDouble / refWriteEscapedBackslash 是快路径引入前的逐字节
// 参考实现（del_writer.go 历史版本逐字拷贝）。TestEscapeFastPathEquivalence
// 用它证明新增的 strings.Index 快路径与旧逻辑对任意输入逐字节等价。
func refWriteEscapedDouble(s string, charDel string) string {
	var out strings.Builder
	last := 0
	if len(charDel) == 1 {
		delim := charDel[0]
		for i := 0; i < len(s); i++ {
			if s[i] == delim {
				out.WriteString(s[last:i])
				out.WriteString(charDel)
				out.WriteString(charDel)
				last = i + 1
			}
		}
		out.WriteString(s[last:])
		return out.String()
	}
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], charDel) {
			out.WriteString(s[last:i])
			out.WriteString(charDel)
			out.WriteString(charDel)
			i += len(charDel) - 1
			last = i + 1
		}
	}
	out.WriteString(s[last:])
	return out.String()
}

func refWriteEscapedBackslash(s string, charDel string, escape string) string {
	if escape == "" {
		return s
	}
	var out strings.Builder
	last := 0
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], escape):
			out.WriteString(s[last:i])
			out.WriteString(escape)
			out.WriteString(escape)
			i += len(escape)
			last = i
		case strings.HasPrefix(s[i:], charDel):
			out.WriteString(s[last:i])
			out.WriteString(escape)
			out.WriteString(charDel)
			i += len(charDel)
			last = i
		default:
			i++
		}
	}
	out.WriteString(s[last:])
	return out.String()
}

// TestEscapeFastPathEquivalence 用「含/不含分隔符、单/多字节、escape 与
// charDel 各种组合」的输入，逐字节对比快路径实现与旧参考实现。
func TestEscapeFastPathEquivalence(t *testing.T) {
	cases := []struct {
		s       string
		charDel string
		escape  string
	}{
		// 快路径命中（无特殊字符）
		{"hello world plain", `"`, `\`},
		{"", `"`, `\`},
		{"1234567890", `"`, `"`},
		// 快路径未命中（含特殊字符）
		{`test "quoted" value`, `"`, `\`},
		{`test "quoted" value`, `"`, `"`},
		{`back\slash`, `"`, `\`},
		{`both " and \ here`, `"`, `\`},
		{"a||b", "||", `\`},
		{"c!!d", "||", "!!"},
		{"a<<<b<<<c", "<<<", "!!"},
		// 多字节 escape 与 charDel 有公共字节
		{"x!!||y", "!!", "!!"},
		{"prefix!!suffix", "!!", "!"},
		{"unicode 中文 plain", `"`, `\`},
		{"带\"引号中文", `"`, `\`},
	}
	for _, c := range cases {
		t.Run("backslash/"+c.charDel+"/"+c.escape, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewDelWriter(&buf, &config.DelModifier{CharDel: c.charDel, Escape: c.escape}, false, nil)
			w.writeEscapedBackslash(c.s, c.charDel, c.escape)
			w.bw.Flush()
			want := refWriteEscapedBackslash(c.s, c.charDel, c.escape)
			if got := buf.String(); got != want {
				t.Errorf("writeEscapedBackslash(%q, %q, %q) = %q, want %q", c.s, c.charDel, c.escape, got, want)
			}
		})
		t.Run("double/"+c.charDel, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewDelWriter(&buf, &config.DelModifier{CharDel: c.charDel, Escape: c.charDel}, false, nil)
			w.writeEscapedDouble(c.s, c.charDel)
			w.bw.Flush()
			want := refWriteEscapedDouble(c.s, c.charDel)
			if got := buf.String(); got != want {
				t.Errorf("writeEscapedDouble(%q, %q) = %q, want %q", c.s, c.charDel, got, want)
			}
		})
	}
}
