package sqlfuzz

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestSamplerJSONRoundTrip guards the contract between `sqlfuzz sample` and
// `sqlfuzz generate --sample-file`: the bytes SamplerJSON emits must reload to the
// same snapshot, and must match what SaveSampler writes to a file.
func TestSamplerJSONRoundTrip(t *testing.T) {
	want := &Sampler{
		Columns:     map[string][]string{"id": {"1", "2"}, "name": {"bob"}},
		ColumnNames: []string{"id", "name"},
		TypeFamily:  map[string]string{"id": "integer", "name": "string"},
	}
	b, err := SamplerJSON(want)
	if err != nil {
		t.Fatalf("SamplerJSON: %v", err)
	}
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Fatalf("SamplerJSON must end with a newline, got %q", b)
	}
	got, err := LoadSamplerBytes(b)
	if err != nil {
		t.Fatalf("LoadSamplerBytes: %v", err)
	}
	if !equalSampler(want, got) {
		t.Fatalf("round trip changed snapshot: want %+v, got %+v", want, got)
	}

	path := filepath.Join(t.TempDir(), "sample.json")
	if err := SaveSampler(path, want); err != nil {
		t.Fatalf("SaveSampler: %v", err)
	}
	fileBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved sample: %v", err)
	}
	if !bytes.Equal(fileBytes, b) {
		t.Fatalf("SaveSampler bytes differ from SamplerJSON")
	}
}

func equalSampler(a, b *Sampler) bool {
	if len(a.Columns) != len(b.Columns) || len(a.ColumnNames) != len(b.ColumnNames) || len(a.TypeFamily) != len(b.TypeFamily) {
		return false
	}
	for k, av := range a.Columns {
		bv, ok := b.Columns[k]
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if av[i] != bv[i] {
				return false
			}
		}
	}
	for i := range a.ColumnNames {
		if a.ColumnNames[i] != b.ColumnNames[i] {
			return false
		}
	}
	for k, v := range a.TypeFamily {
		if b.TypeFamily[k] != v {
			return false
		}
	}
	return true
}
