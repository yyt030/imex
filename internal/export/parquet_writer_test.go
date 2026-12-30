package export

import (
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"

	"github.com/imex/internal/config"
)

// parquetRowsPerRowGroup is the tunable behind the writer's row-group cap. A
// test that overrides it must restore it; the production default is asserted
// separately so an accidental revert to parquet-go's unbounded default
// (math.MaxInt64, which buffers the whole dataset in RAM) is caught.
func TestParquetWriter_RowGroupCapWiring(t *testing.T) {
	saved := parquetRowsPerRowGroup
	parquetRowsPerRowGroup = 1000
	defer func() { parquetRowsPerRowGroup = saved }()

	path := filepath.Join(t.TempDir(), "out.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	w, err := NewParquetWriter(f, []string{"id", "name"}, nil, config.CompressionNone)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2500; i++ {
		if err := w.WriteRow([]interface{}{int64(i), "value"}); err != nil {
			t.Fatalf("write row %d: %v", i, err)
		}
	}
	if err := w.WriteFooter(); err != nil {
		t.Fatalf("WriteFooter: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	file, err := parquet.OpenFile(pf, st.Size())
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if got := len(file.RowGroups()); got != 3 {
		t.Fatalf("row groups = %d, want 3 (2500 rows capped at %d per group)", got, parquetRowsPerRowGroup)
	}
}

func TestParquetDefaultRowGroupCapIsBounded(t *testing.T) {
	if DefaultParquetRowsPerRowGroup <= 0 || DefaultParquetRowsPerRowGroup > 1_000_000 {
		t.Fatalf("DefaultParquetRowsPerRowGroup = %d: must be a bounded row count, not parquet-go's unbounded default", DefaultParquetRowsPerRowGroup)
	}
}

// TestParquetWriterAppliesTheRequestedCodec pins what the --compress page codec
// actually writes: the codec is part of each column chunk's footer metadata, so
// this reads it back with parquet-go instead of trusting the constructor. The
// default must stay UNCOMPRESSED — switching it would change the bytes of every
// existing Parquet export.
func TestParquetWriterAppliesTheRequestedCodec(t *testing.T) {
	cases := []struct {
		name  string
		codec string
		want  format.CompressionCodec
	}{
		{"none is the default and means uncompressed", config.CompressionNone, format.Uncompressed},
		{"snappy", config.CompressionSnappy, format.Snappy},
		{"zstd", config.CompressionZstd, format.Zstd},
		{"empty behaves like none", "", format.Uncompressed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "out.parquet")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			w, err := NewParquetWriter(f, []string{"id", "s"}, nil, c.codec)
			if err != nil {
				t.Fatalf("NewParquetWriter(%q): %v", c.codec, err)
			}
			for i := 0; i < 200; i++ {
				if err := w.WriteRow([]interface{}{int64(i), "abcdefghijabcdefghij"}); err != nil {
					t.Fatalf("write row %d: %v", i, err)
				}
			}
			if err := w.WriteFooter(); err != nil {
				t.Fatalf("WriteFooter: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			pf, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer pf.Close()
			file, err := parquet.OpenFile(pf, st.Size())
			if err != nil {
				t.Fatalf("OpenFile: %v", err)
			}
			md := file.Metadata()
			if len(md.RowGroups) == 0 || len(md.RowGroups[0].Columns) == 0 {
				t.Fatal("no column chunks written")
			}
			for _, ch := range md.RowGroups[0].Columns {
				if got := ch.MetaData.Codec; got != c.want {
					t.Fatalf("codec = %s, want %s", got, c.want)
				}
			}
		})
	}
}

func TestParquetWriterRejectsUnknownCodec(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := NewParquetWriter(f, []string{"id"}, nil, "gzip"); err == nil {
		t.Fatal("NewParquetWriter accepted an unknown codec: a silent fall back to uncompressed would hide the typo")
	}
}

// TestParquetWriterReusesArenaAcrossBatches writes more than one parquetWriteBatch
// of rows whose values are unique, including empty strings and NULLs. The writer
// reuses its arena and row maps after every flush; a value that was not copied
// out of the arena before the reset would surface here as a later row's payload.
func TestParquetWriterReusesArenaAcrossBatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reuse.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewParquetWriter(f, []string{"id", "note", "empty", "nullable"}, nil, config.CompressionNone)
	if err != nil {
		t.Fatal(err)
	}
	const total = parquetWriteBatch*2 + 37
	for i := 0; i < total; i++ {
		nullable := []byte("blob-" + strconv.Itoa(i))
		if i%7 == 0 {
			nullable = nil
		}
		if err := w.WriteRawRow([]sql.RawBytes{
			sql.RawBytes("id-" + strconv.Itoa(i)),
			sql.RawBytes("payload-" + strconv.Itoa(i) + "-" + strings.Repeat("x", i%31)),
			sql.RawBytes(""),
			nullable,
		}); err != nil {
			t.Fatalf("write row %d: %v", i, err)
		}
	}
	if err := w.WriteFooter(); err != nil {
		t.Fatalf("WriteFooter: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	pf, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	reader := parquet.NewReader(pf)
	defer reader.Close()

	buf := make([]parquet.Row, total)
	n, err := reader.ReadRows(buf)
	if err != nil && err != io.EOF {
		t.Fatalf("ReadRows: %v", err)
	}
	if n != total {
		t.Fatalf("rows = %d, want %d", n, total)
	}
	colIndex := make(map[string]int)
	for i, f := range reader.Schema().Fields() {
		colIndex[f.Name()] = i
	}
	for i := 0; i < n; i++ {
		row := make(map[int]parquet.Value, len(buf[i]))
		for _, v := range buf[i] {
			row[v.Column()] = v
		}
		wantID := "id-" + strconv.Itoa(i)
		wantNote := "payload-" + strconv.Itoa(i) + "-" + strings.Repeat("x", i%31)
		if got := parquetCellText(row[colIndex["id"]]); got != wantID {
			t.Fatalf("row %d id = %q, want %q", i, got, wantID)
		}
		if got := parquetCellText(row[colIndex["note"]]); got != wantNote {
			t.Fatalf("row %d note = %q, want %q", i, got, wantNote)
		}
		if v := row[colIndex["empty"]]; v.IsNull() || len(v.ByteArray()) != 0 {
			t.Fatalf("row %d empty = %#v, want an empty non-null value", i, v)
		}
		if i%7 == 0 {
			if v, ok := row[colIndex["nullable"]]; ok && !v.IsNull() {
				t.Fatalf("row %d nullable = %#v, want null", i, v)
			}
		} else if got := parquetCellText(row[colIndex["nullable"]]); got != "blob-"+strconv.Itoa(i) {
			t.Fatalf("row %d nullable = %q", i, got)
		}
	}
}

func parquetCellText(v parquet.Value) string {
	if v.IsNull() {
		return "<null>"
	}
	return string(v.ByteArray())
}
