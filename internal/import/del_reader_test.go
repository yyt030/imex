package _import

import (
	"bufio"
	"io"
	"strings"
	"testing"
	"time"

	"fmt"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

func TestDelReader_ReadHeader(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		readCols    bool
		expected    []string
		expectError bool
	}{
		{
			name:        "read column names",
			input:       "\"id\",\"name\",\"email\"\n",
			readCols:    true,
			expected:    []string{"id", "name", "email"},
			expectError: false,
		},
		{
			name:        "skip column names",
			input:       "\"id\",\"name\",\"email\"\n",
			readCols:    false,
			expected:    nil,
			expectError: false,
		},
		{
			name:        "empty input with read columns",
			input:       "",
			readCols:    true,
			expected:    nil,
			expectError: true,
		},
		{
			name:        "unquoted column names",
			input:       "id,name,email\n",
			readCols:    true,
			expected:    []string{"id", "name", "email"},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := bufio.NewReader(strings.NewReader(tt.input))
			mod := &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			}
			delReader := NewDelReader(reader, mod, tt.readCols)

			columns, err := delReader.ReadHeader()
			if (err != nil) != tt.expectError {
				t.Errorf("ReadHeader() error = %v, wantError %v", err, tt.expectError)
				return
			}
			if !tt.expectError {
				if len(columns) != len(tt.expected) {
					t.Errorf("ReadHeader() columns length = %d, want %d", len(columns), len(tt.expected))
					return
				}
				for i, col := range columns {
					if col != tt.expected[i] {
						t.Errorf("ReadHeader() column[%d] = %q, want %q", i, col, tt.expected[i])
					}
				}
			}
		})
	}
}

func TestDelReader_ReadRow(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		mod         *config.DelModifier
		expected    []interface{}
		expectError bool
	}{
		{
			name:  "simple quoted values",
			input: "\"Alice\",\"Bob\",\"Charlie\"\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"Alice", "Bob", "Charlie"},
			expectError: false,
		},
		{
			name:  "unquoted values",
			input: "1,Alice,30\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"1", "Alice", "30"},
			expectError: false,
		},
		{
			name:  "mixed quoted and unquoted",
			input: "1,\"Alice\",30.5\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"1", "Alice", "30.5"},
			expectError: false,
		},
		{
			name:  "empty fields (NULL)",
			input: "1,,Alice\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"1", nil, "Alice"},
			expectError: false,
		},
		{
			name:  "escaped quotes",
			input: "\"Alice \"\"The Great\"\"\",\"Bob\"\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"Alice \"The Great\"", "Bob"},
			expectError: false,
		},
		{
			name:  "custom delimiters",
			input: "'Alice'|'Bob'\n",
			mod: &config.DelModifier{
				CharDel: `'`,
				ColDel:  "|",
				RowDel:  "\n",
				Escape:  `'`,
			},
			expected:    []interface{}{"Alice", "Bob"},
			expectError: false,
		},
		{
			name:  "multi-byte delimiters",
			input: "\"Alice\"||\"Bob\"\n",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  "||",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    []interface{}{"Alice", "Bob"},
			expectError: false,
		},
		{
			name:  "multi-byte char delimiter escaped with backslash",
			input: "||a\\||b||\n",
			mod: &config.DelModifier{
				CharDel: "||",
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `\`,
			},
			expected:    []interface{}{"a||b"},
			expectError: false,
		},
		{
			name:  "multi-byte escape sequence",
			input: "||a!!||b||\n",
			mod: &config.DelModifier{
				CharDel: "||",
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  "!!",
			},
			expected:    []interface{}{"a||b"},
			expectError: false,
		},
		{
			name:  "empty input",
			input: "",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				RowDel:  "\n",
				Escape:  `"`,
			},
			expected:    nil,
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := bufio.NewReader(strings.NewReader(tt.input))
			delReader := NewDelReader(reader, tt.mod, false)

			values, err := delReader.ReadRow()
			if (err != nil) != tt.expectError {
				t.Errorf("ReadRow() error = %v, wantError %v", err, tt.expectError)
				return
			}
			if !tt.expectError {
				if len(values) != len(tt.expected) {
					t.Errorf("ReadRow() values length = %d, want %d", len(values), len(tt.expected))
					return
				}
				for i, val := range values {
					if val != tt.expected[i] {
						t.Errorf("ReadRow() value[%d] = %v, want %v", i, val, tt.expected[i])
					}
				}
			}
		})
	}
}

func TestDelReader_ParseLine(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		mod      *config.DelModifier
		expected []string
	}{
		{
			name: "simple quoted fields",
			line: "\"Alice\",\"Bob\",\"Charlie\"",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"Alice", "Bob", "Charlie"},
		},
		{
			name: "unquoted fields",
			line: "1,Alice,30",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"1", "Alice", "30"},
		},
		{
			name: "empty fields",
			line: "1,,Alice,,30",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"1", "", "Alice", "", "30"},
		},
		{
			name: "escaped quotes with double-write",
			line: "\"Alice \"\"The Great\"\"\",\"Bob\"",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"Alice \"The Great\"", "Bob"},
		},
		{
			name: "escaped quotes with backslash",
			line: "\"Alice \\\"The Great\\\"\",\"Bob\"",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `\`,
			},
			expected: []string{"Alice \"The Great\"", "Bob"},
		},
		{
			name: "multi-byte column delimiter",
			line: "\"Alice\"||\"Bob\"||\"Charlie\"",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  "||",
				Escape:  `"`,
			},
			expected: []string{"Alice", "Bob", "Charlie"},
		},
		{
			name: "trailing delimiter",
			line: "\"Alice\",\"Bob\",",
			mod: &config.DelModifier{
				CharDel: `"`,
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"Alice", "Bob", ""},
		},
		{
			name: "no char delimiter",
			line: "Alice,Bob,Charlie",
			mod: &config.DelModifier{
				CharDel: "",
				ColDel:  ",",
				Escape:  `"`,
			},
			expected: []string{"Alice", "Bob", "Charlie"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := bufio.NewReader(strings.NewReader(""))
			delReader := NewDelReader(reader, tt.mod, false)

			result, _ := delReader.parseLine([]byte(tt.line), nil, nil)
			if len(result) != len(tt.expected) {
				t.Errorf("parseLine() result length = %d, want %d", len(result), len(tt.expected))
				t.Errorf("result: %v", result)
				return
			}
			for i, field := range result {
				if field != tt.expected[i] {
					t.Errorf("parseLine() field[%d] = %q, want %q", i, field, tt.expected[i])
				}
			}
		})
	}
}

func TestDelReader_MultipleRows(t *testing.T) {
	input := `"id","name","email"
1,"Alice","alice@example.com"
2,"Bob","bob@example.com"
3,"Charlie","charlie@example.com"
`

	reader := bufio.NewReader(strings.NewReader(input))
	mod := &config.DelModifier{
		CharDel: `"`,
		ColDel:  ",",
		RowDel:  "\n",
		Escape:  `"`,
	}
	delReader := NewDelReader(reader, mod, true)

	// Read header
	columns, err := delReader.ReadHeader()
	if err != nil {
		t.Errorf("ReadHeader() error = %v", err)
		return
	}
	if len(columns) != 3 {
		t.Errorf("ReadHeader() columns length = %d, want 3", len(columns))
		return
	}

	// Read first row
	values1, err := delReader.ReadRow()
	if err != nil {
		t.Errorf("ReadRow() 1 error = %v", err)
		return
	}
	if len(values1) != 3 {
		t.Errorf("ReadRow() 1 values length = %d, want 3", len(values1))
		return
	}
	if values1[0] != "1" || values1[1] != "Alice" || values1[2] != "alice@example.com" {
		t.Errorf("ReadRow() 1 values = %v, want [1, Alice, alice@example.com]", values1)
	}

	// Read second row
	values2, err := delReader.ReadRow()
	if err != nil {
		t.Errorf("ReadRow() 2 error = %v", err)
		return
	}
	if values2[0] != "2" || values2[1] != "Bob" || values2[2] != "bob@example.com" {
		t.Errorf("ReadRow() 2 values = %v, want [2, Bob, bob@example.com]", values2)
	}

	// Read third row
	values3, err := delReader.ReadRow()
	if err != nil {
		t.Errorf("ReadRow() 3 error = %v", err)
		return
	}
	if values3[0] != "3" || values3[1] != "Charlie" || values3[2] != "charlie@example.com" {
		t.Errorf("ReadRow() 3 values = %v, want [3, Charlie, charlie@example.com]", values3)
	}

	// Read fourth row (should be EOF)
	_, err = delReader.ReadRow()
	if err != io.EOF {
		t.Errorf("ReadRow() 4 expected EOF, got %v", err)
	}
}

func TestDelReader_ReverseModifiers(t *testing.T) {
	tests := []struct {
		name     string
		mod      *config.DelModifier
		kinds    []common.ColumnKind
		line     string
		expected []interface{}
	}{
		{
			name: "string column passthrough",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			kinds:    []common.ColumnKind{common.KindUnknown},
			line:     `"a,b"`,
			expected: []interface{}{"a,b"},
		},
		{
			name: "date slash format reversed",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				DateFmt: "yyyy/MM/dd",
			},
			kinds:    []common.ColumnKind{common.KindDate},
			line:     `"2026/03/15"`,
			expected: []interface{}{"2026-03-15"},
		},
		{
			name: "timestamp reversed",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				TimestampFmt: "yyyy/MM/dd HH:mm:ss",
			},
			kinds:    []common.ColumnKind{common.KindTimestamp},
			line:     `"2026/03/15 10:30:00"`,
			expected: []interface{}{"2026-03-15 10:30:00"},
		},
		{
			name: "dameng zone timestamp gets its offset separated",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			kinds: []common.ColumnKind{common.KindTimestampTZ},
			line:  `"2024-05-06 07:08:09.123456+08:00"`,
			expected: []interface{}{
				"2024-05-06 07:08:09.123456 +08:00",
			},
		},
		{
			name: "dameng zone timestamp ignores the text modifiers",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
				TimestampFmt: "yyyy/MM/dd HH:mm:ss",
			},
			kinds: []common.ColumnKind{common.KindTimestampTZ},
			line:  `"2024-05-06 07:08:09.123456+08:00"`,
			expected: []interface{}{
				"2024-05-06 07:08:09.123456 +08:00",
			},
		},
		{
			name: "no kinds set - passthrough",
			mod: &config.DelModifier{
				CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`,
			},
			kinds:    nil,
			line:     `"1234.56"`,
			expected: []interface{}{"1234.56"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := NewDelReader(bufio.NewReader(strings.NewReader(tt.line+"\n")), tt.mod, false)
			reader.SetColumnKinds(tt.kinds)
			got, err := reader.ReadRow()
			if err != nil {
				t.Fatalf("ReadRow() error = %v", err)
			}
			if len(got) != len(tt.expected) {
				t.Fatalf("got %d fields, want %d: %#v", len(got), len(tt.expected), got)
			}
			for i := range got {
				if fmt.Sprint(got[i]) != fmt.Sprint(tt.expected[i]) {
					t.Errorf("field %d = %v, want %v", i, got[i], tt.expected[i])
				}
			}
		})
	}
}

// TestSeparateTimestampOffset pins the one text shape Dameng's zone-bearing
// timestamp columns take. The spaced forms are what a real DM8 accepted, and the
// instant it stored matched the offset in the text for +08:00, -07:00 and +00:00,
// at 0, 3 and 6 fractional digits, and for year 0001.
func TestSeparateTimestampOffset(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"2024-05-06 07:08:09.123456+08:00", "2024-05-06 07:08:09.123456 +08:00"},
		{"2024-12-31 23:59:59.999999-07:00", "2024-12-31 23:59:59.999999 -07:00"},
		{"0001-01-01 00:00:00+00:00", "0001-01-01 00:00:00 +00:00"},
		{"2024-05-06 07:08:09+08:00", "2024-05-06 07:08:09 +08:00"},
		// Already the accepted shape, or text with no offset in it: untouched.
		{"2024-05-06 07:08:09.123456 +08:00", "2024-05-06 07:08:09.123456 +08:00"},
		{"2024-05-06 07:08:09.123456", "2024-05-06 07:08:09.123456"},
		{"", ""},
		{"+08:00", "+08:00"},
		// Not an offset the server would read: no colon, or no digit in front of
		// the sign. Left alone so the server reports the value rather than a
		// rewrite of it.
		{"2024-05-06 07:08:09.123456+0800", "2024-05-06 07:08:09.123456+0800"},
		{"text+08:00", "text+08:00"},
	}
	for _, c := range cases {
		if got := separateTimestampOffset(c.in); got != c.want {
			t.Errorf("separateTimestampOffset(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDelReader_LargeRecord(t *testing.T) {
	// Build a single DEL record of ~12 MB to verify the unbounded reader.
	const targetSize = 12 << 20
	payloadLen := targetSize - 16 // account for quotes + newline
	payload := strings.Repeat("x", payloadLen)

	input := "\"" + payload + "\"\n"
	r := bufio.NewReader(strings.NewReader(input))
	mod := &config.DelModifier{
		CharDel: `"`,
		ColDel:  ",",
		RowDel:  "\n",
		Escape:  `"`,
	}
	dr := NewDelReader(r, mod, false)

	row, err := dr.ReadRow()
	if err != nil {
		t.Fatalf("ReadRow: %v", err)
	}
	if len(row) != 1 {
		t.Fatalf("expected 1 field, got %d", len(row))
	}
	got, ok := row[0].(string)
	if !ok {
		t.Fatalf("expected string, got %T", row[0])
	}
	if len(got) != payloadLen {
		t.Fatalf("payload length: got %d, want %d", len(got), payloadLen)
	}
}

// An empty column delimiter is rejected by the CLI (validateDelimiters), so the
// only way to reach it is constructing a DelReader directly. Prefix comparisons
// against an empty delimiter succeed at every position, which previously meant
// parseLine never returned.
func TestDelReader_EmptyColDelTerminates(t *testing.T) {
	mod := &config.DelModifier{CharDel: `"`, ColDel: "", RowDel: "\n", Escape: `"`}
	d := NewDelReader(bufio.NewReader(strings.NewReader("x\n")), mod, false)

	done := make(chan []string, 1)
	go func() {
		fields, _ := d.parseLine([]byte(`1,"a"`), nil, nil)
		done <- fields
	}()

	select {
	case fields := <-done:
		if len(fields) != 1 || fields[0] != `1,"a"` {
			t.Errorf("fields = %q, want [1,\"a\"]", fields)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("parseLine did not return with an empty column delimiter")
	}
}

// TestDelReader_BindFixups pins where the target engine's value adapter is
// applied — after the hex decode and after the text modifiers, at the file
// position it was given, and not at all for a NULL field. The adapters are the
// test's own markers, because the numbers belong to internal/backend (pinned in
// bind_dameng_test.go) and what is under test here is the reader's wiring: a
// decoded payload must arrive as bytes, the file's text as text, and a column the
// engine said nothing about must be untouched.
func TestDelReader_BindFixups(t *testing.T) {
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	called := map[int]int{}
	mark := func(idx int) func(interface{}) interface{} {
		return func(v interface{}) interface{} {
			called[idx]++
			switch x := v.(type) {
			case string:
				return fmt.Sprintf("#%d:%s", idx, x)
			case []byte:
				return fmt.Sprintf("#%d:bytes(%d=%x)", idx, len(x), x)
			default:
				return fmt.Sprintf("#%d:%T", idx, v)
			}
		}
	}
	line := "12345678901234567890,0xaa,,\"0xaa\",0xzz\n"
	binds := []func(interface{}) interface{}{mark(0), mark(1), mark(2), mark(3), nil}

	d := NewDelReader(bufio.NewReader(strings.NewReader(line)), mod, false)
	d.SetBinaryColumns([]bool{false, true, false, false, true})
	d.SetBindFixups(binds)
	got, err := d.ReadRow()
	if err != nil {
		t.Fatalf("ReadRow: %v", err)
	}
	want := []interface{}{
		"#0:12345678901234567890",
		"#1:bytes(1=aa)",
		nil,
		"#3:0xaa",
		// A binary column whose token is not decodable stays the file's text and
		// the adapter still sees whatever the reader produced for it.
		"0xzz",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("row = %#v, want %#v", got, want)
	}
	if called[2] != 0 {
		t.Errorf("a NULL field reached its adapter %d times", called[2])
	}

	// Without adapters — the answer MySQL and PostgreSQL give for every column —
	// the row is exactly what this reader has always produced: text for text
	// fields, bytes for a decoded payload.
	plain := NewDelReader(bufio.NewReader(strings.NewReader(line)), mod, false)
	plain.SetBinaryColumns([]bool{false, true, false, false, true})
	plain.SetBindFixups(nil)
	got, err = plain.ReadRow()
	if err != nil {
		t.Fatalf("ReadRow without binds: %v", err)
	}
	if got[0] != "12345678901234567890" || got[2] != nil || got[3] != "0xaa" {
		t.Errorf("row = %#v, want the file's own text and NULL", got)
	}
	if b, ok := got[1].([]byte); !ok || len(b) != 1 || b[0] != 0xaa {
		t.Errorf("binary column = %#v, want the decoded payload", got[1])
	}

	// The adapter runs after --date-fmt is reversed, so what the engine is asked
	// about is the canonical text, not the file's layout.
	dm := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`, DateFmt: "yyyy/MM/dd"}
	var saw string
	dd := NewDelReader(bufio.NewReader(strings.NewReader(`"2026/03/15"`+"\n")), dm, false)
	dd.SetColumnKinds([]common.ColumnKind{common.KindDate})
	dd.SetBindFixups([]func(interface{}) interface{}{
		func(v interface{}) interface{} { saw = v.(string); return v },
	})
	if _, err := dd.ReadRow(); err != nil {
		t.Fatalf("ReadRow with date modifier: %v", err)
	}
	if saw != "2026-03-15" {
		t.Errorf("adapter saw %q, want the canonical date text", saw)
	}
}

// TestDelReaderTypedBinaryNull pins the mssql-specific NULL form: a binary
// column's NULL must reach the driver as a typed []byte(nil) so go-mssqldb
// declares varbinary(max), not nvarchar(1). Non-binary NULLs and every reader
// that leaves the flag off keep binding a bare nil.
func TestDelReaderTypedBinaryNull(t *testing.T) {
	mod := &config.DelModifier{CharDel: `"`, ColDel: ",", RowDel: "\n", Escape: `"`}
	line := ",0xaa,\n" // col0 NULL (text), col1 binary payload, col2 NULL (binary)

	d := NewDelReader(bufio.NewReader(strings.NewReader(line)), mod, false)
	d.SetBinaryColumns([]bool{false, true, true})
	d.SetTypedBinaryNull(true)
	got, err := d.ReadRow()
	if err != nil {
		t.Fatalf("ReadRow: %v", err)
	}
	if got[0] != nil {
		t.Errorf("text NULL = %#v, want bare nil", got[0])
	}
	if b, ok := got[1].([]byte); !ok || len(b) != 1 || b[0] != 0xaa {
		t.Errorf("binary payload = %#v, want [0xaa]", got[1])
	}
	if b, ok := got[2].([]byte); !ok || b != nil {
		t.Errorf("binary NULL = %#v (type %T), want typed []byte(nil)", got[2], got[2])
	}

	// Flag off: binary NULL is a bare nil (the other engines' behaviour).
	plain := NewDelReader(bufio.NewReader(strings.NewReader(line)), mod, false)
	plain.SetBinaryColumns([]bool{false, true, true})
	row, err := plain.ReadRow()
	if err != nil {
		t.Fatalf("ReadRow plain: %v", err)
	}
	if row[2] != nil {
		t.Errorf("binary NULL without flag = %#v, want bare nil", row[2])
	}
}
