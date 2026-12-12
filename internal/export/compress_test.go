package export

import (
	"bytes"
	"io"
	"testing"

	"github.com/imex/internal/config"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

func TestNewCompressorPassThrough(t *testing.T) {
	cfg := config.NewExportConfig() // Compress = none
	var buf bytes.Buffer
	w, closeFn := newCompressor(&buf, cfg)
	payload := []byte("\"id\",\"name\"\n1,\"alice\"\n")
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), payload) {
		t.Errorf("none passthrough = %q, want %q", buf.Bytes(), payload)
	}
}

func TestNewCompressorZstdRoundTrip(t *testing.T) {
	cfg := config.NewExportConfig()
	cfg.Compress = config.CompressionZstd
	var buf bytes.Buffer
	w, closeFn := newCompressor(&buf, cfg)
	payload := []byte("\"id\",\"name\"\n1,\"alice\"\n2,\"bob\"\n")
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(buf.Bytes(), payload) {
		t.Fatal("compressed bytes unexpectedly equal raw payload")
	}

	dec, err := zstd.NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(dec)
	dec.Close()
	if err != nil {
		t.Fatalf("decompress: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("round trip = %q, want %q", got, payload)
	}
}

func TestNewCompressorSnappyRoundTrip(t *testing.T) {
	cfg := config.NewExportConfig()
	cfg.Compress = config.CompressionSnappy
	var buf bytes.Buffer
	w, closeFn := newCompressor(&buf, cfg)
	payload := []byte("\"id\",\"name\"\n1,\"alice\"\n2,\"bob\"\n")
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(buf.Bytes(), payload) {
		t.Fatal("compressed bytes unexpectedly equal raw payload")
	}
	// Snappy framed stream starts with the stream identifier.
	if !bytes.HasPrefix(buf.Bytes(), []byte{0xff, 0x06, 0x00, 0x00, 's', 'N', 'a', 'P', 'p', 'Y'}) {
		t.Errorf("snappy frame missing stream identifier: %x", buf.Bytes()[:min(10, len(buf.Bytes()))])
	}
	dec := snappy.NewReader(bytes.NewReader(buf.Bytes()))
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatalf("decompress: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("round trip = %q, want %q", got, payload)
	}
}

func TestNewCompressorParquetSkipsFileFrame(t *testing.T) {
	// Parquet's --compress is a page codec; the file-level wrapper must stay a
	// no-op even when the value names a codec, or a frame epilogue would be
	// appended after the Parquet footer and break the container.
	cfg := config.NewExportConfig()
	cfg.Format = config.FormatParquet
	cfg.Compress = config.CompressionZstd
	var buf bytes.Buffer
	w, closeFn := newCompressor(&buf, cfg)
	payload := []byte("PAR1...footer")
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := closeFn(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), payload) {
		t.Errorf("parquet must bypass file-level compression, got %x want %x", buf.Bytes(), payload)
	}
}

func TestNewCompressorCloseIdempotent(t *testing.T) {
	cfg := config.NewExportConfig()
	cfg.Compress = config.CompressionZstd
	var buf bytes.Buffer
	w, closeFn := newCompressor(&buf, cfg)
	w.Write([]byte("data"))
	if err := closeFn(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := closeFn(); err != nil {
		t.Fatalf("second (deferred) close: %v", err)
	}
}
