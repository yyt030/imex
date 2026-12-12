package _import

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/imex/internal/config"
	"github.com/klauspost/compress/zstd"
)

func TestWantDecompress(t *testing.T) {
	cases := []struct {
		name     string
		compress string
		format   string
		path     string
		want     bool
		wantErr  bool
	}{
		{"explicit zstd", config.CompressionZstd, config.FormatDel, "x.del", true, false},
		{"explicit none ignores suffix", config.CompressionNone, config.FormatDel, "x.del.zst", false, false},
		{"auto from .zst", "", config.FormatDel, "x.del.zst", true, false},
		{"auto case-insensitive suffix", "", config.FormatSQL, "X.SQL.ZST", true, false},
		{"auto no suffix", "", config.FormatDel, "x.del", false, false},
		{"parquet never", "", config.FormatParquet, "x.parquet.zst", false, false},
		{"parquet explicit zstd refused", config.CompressionZstd, config.FormatParquet, "x.parquet", false, true},
		{"parquet explicit none ok", config.CompressionNone, config.FormatParquet, "x.parquet", false, false},
		{"invalid value", "gzip", config.FormatDel, "x.del", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wantDecompress(tc.compress, tc.format, tc.path)
			if (err != nil) != tc.wantErr {
				t.Fatalf("wantDecompress err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("wantDecompress = %v, want %v", got, tc.want)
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

	r, closeFn := newDecompressor(bytes.NewReader(buf.Bytes()), true)
	got, err := io.ReadAll(r)
	closeFn()
	if err != nil {
		t.Fatalf("decompress read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("round trip = %q, want %q", got, payload)
	}

	// want=false passes bytes through untouched.
	r2, closeFn2 := newDecompressor(bytes.NewReader(payload), false)
	got2, _ := io.ReadAll(r2)
	closeFn2()
	if !bytes.Equal(got2, payload) {
		t.Errorf("passthrough = %q, want %q", got2, payload)
	}
}

func TestDecompressorTruncatedFrame(t *testing.T) {
	var buf bytes.Buffer
	enc, _ := zstd.NewWriter(&buf)
	enc.Write([]byte(strings.Repeat("x", 1024)))
	enc.Close()
	truncated := buf.Bytes()[:len(buf.Bytes())-4] // drop frame tail
	r, closeFn := newDecompressor(bytes.NewReader(truncated), true)
	_, err := io.ReadAll(r)
	closeFn()
	if err == nil {
		t.Error("truncated zstd frame should surface a read error")
	}
}
