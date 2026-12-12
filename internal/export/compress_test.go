package export

import (
	"bytes"
	"io"
	"testing"

	"github.com/imex/internal/config"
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
