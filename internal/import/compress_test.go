package _import

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/imex/internal/config"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

func TestWantDecompress(t *testing.T) {
	cases := []struct {
		name     string
		compress string
		format   string
		path     string
		want     string
		wantErr  bool
	}{
		{"explicit zstd", config.CompressionZstd, config.FormatDel, "x.del", config.CompressionZstd, false},
		{"explicit snappy", config.CompressionSnappy, config.FormatDel, "x.del", config.CompressionSnappy, false},
		{"explicit none ignores suffix", config.CompressionNone, config.FormatDel, "x.del.zst", "", false},
		{"auto from .zst", "", config.FormatDel, "x.del.zst", config.CompressionZstd, false},
		{"auto from .snz", "", config.FormatDel, "x.del.snz", config.CompressionSnappy, false},
		{"auto case-insensitive zst suffix", "", config.FormatSQL, "X.SQL.ZST", config.CompressionZstd, false},
		{"auto case-insensitive snz suffix", "", config.FormatSQL, "X.SQL.SNZ", config.CompressionSnappy, false},
		{"auto no suffix", "", config.FormatDel, "x.del", "", false},
		// Parquet accepts but ignores --compress at the file boundary: the page
		// codec comes from the footer, even when the name or suffix looks compressed.
		{"parquet auto with .zst suffix", "", config.FormatParquet, "x.parquet.zst", "", false},
		{"parquet explicit zstd ignored", config.CompressionZstd, config.FormatParquet, "x.parquet", "", false},
		{"parquet explicit snappy ignored", config.CompressionSnappy, config.FormatParquet, "x.parquet", "", false},
		{"parquet explicit none", config.CompressionNone, config.FormatParquet, "x.parquet", "", false},
		{"invalid value", "gzip", config.FormatDel, "x.del", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wantDecompress(tc.compress, tc.format, tc.path)
			if (err != nil) != tc.wantErr {
				t.Fatalf("wantDecompress err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("wantDecompress = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDecompressorRoundTrip(t *testing.T) {
	payload := []byte("id,name\n1,alice\n2,bob\n")
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	r, closeFn := newDecompressor(bytes.NewReader(buf.Bytes()), config.CompressionZstd)
	got, err := io.ReadAll(r)
	closeFn()
	if err != nil {
		t.Fatalf("decompress read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("round trip = %q, want %q", got, payload)
	}

	// empty codec passes bytes through untouched.
	r2, closeFn2 := newDecompressor(bytes.NewReader(payload), "")
	got2, _ := io.ReadAll(r2)
	closeFn2()
	if !bytes.Equal(got2, payload) {
		t.Errorf("passthrough = %q, want %q", got2, payload)
	}
}

func TestSnappyDecompressorRoundTrip(t *testing.T) {
	payload := []byte("id,name\n1,alice\n2,bob\n")
	var buf bytes.Buffer
	enc := snappy.NewBufferedWriter(&buf)
	if _, err := enc.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	r, closeFn := newDecompressor(bytes.NewReader(buf.Bytes()), config.CompressionSnappy)
	got, err := io.ReadAll(r)
	closeFn()
	if err != nil {
		t.Fatalf("snappy decompress read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("snappy round trip = %q, want %q", got, payload)
	}
}

func TestDecompressorTruncatedFrame(t *testing.T) {
	var buf bytes.Buffer
	enc, _ := zstd.NewWriter(&buf)
	enc.Write([]byte(strings.Repeat("x", 1024)))
	enc.Close()
	truncated := buf.Bytes()[:len(buf.Bytes())-4] // drop frame tail
	r, closeFn := newDecompressor(bytes.NewReader(truncated), config.CompressionZstd)
	_, err := io.ReadAll(r)
	closeFn()
	if err == nil {
		t.Error("truncated zstd frame should surface a read error")
	}
}
