package export

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

func TestShardPartFileNames(t *testing.T) {
	cases := []struct {
		output string
		idx    int
		want   string
	}{
		{"/data/orders.del", 0, "/data/orders.part0000.del"},
		{"/data/orders.del", 12, "/data/orders.part0012.del"},
		{"/data/archive.tar.sql", 3, "/data/archive.tar.part0003.sql"},
		{"/data/orders", 7, "/data/orders.part0007"},
	}
	for _, tc := range cases {
		if got := shardPartFile(tc.output, tc.idx); got != tc.want {
			t.Errorf("shardPartFile(%q, %d) = %q, want %q", tc.output, tc.idx, got, tc.want)
		}
	}
}

func TestNoMergePartFilesFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	for _, name := range []string{
		"orders.part0002.del",
		"orders.part0010.del",
		"orders.part0000.del",
		"orders.part-notes.del", // non-numeric suffix: not ours
		"orders.partx.del",      // no index: not ours
		"orders.del",            // the default single-file target
		"other.part0000.del",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := noMergePartFiles(output)
	want := []string{
		filepath.Join(dir, "orders.part0000.del"),
		filepath.Join(dir, "orders.part0002.del"),
		filepath.Join(dir, "orders.part0010.del"),
	}
	if len(got) != len(want) {
		t.Fatalf("noMergePartFiles = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("part[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestExistingNoMergeOutputChecksParts(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	if existing, ok := existingNoMergeOutput(output); ok {
		t.Fatalf("empty dir reported existing output %q", existing)
	}

	part := shardPartFile(output, 1)
	if err := os.WriteFile(part, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if existing, ok := existingNoMergeOutput(output); !ok || existing != part {
		t.Fatalf("existingNoMergeOutput = %q, %v; want %q, true", existing, ok, part)
	}
}

func TestRemoveNoMergeOutputsRemovesAllParts(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	targets := []string{
		shardPartFile(output, 0),
		shardPartFile(output, 1),
	}
	for _, f := range targets {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := filepath.Join(dir, "orders.part-notes.del")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	removeNoMergeOutputs(output)
	for _, f := range targets {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("cleanup left %q behind: %v", f, err)
		}
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Errorf("cleanup removed an unrelated sibling: %v", err)
	}
}

func TestFinishNoMergeRemovesStalePartsAndWritesNoManifest(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	cfg := config.NewExportConfig()
	cfg.Output = output
	cfg.Format = config.FormatDel
	cfg.Compress = config.CompressionZstd
	cfg.Threads = 3

	// Two current parts and one stale part from a previous, larger run.
	body0 := []byte("p0")
	body1 := []byte("p1-longer")
	for idx, body := range [][]byte{body0, body1, []byte("stale")} {
		if err := os.WriteFile(shardPartFile(output, idx), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	orig := common.Logger
	t.Cleanup(func() { common.Logger = orig })

	e := &Exporter{
		config:      cfg,
		sqlParser:   NewSQLParser(),
		stats:       common.NewStats(),
		stopMonitor: func() {},
	}
	files := []string{
		filepath.Base(shardPartFile(output, 0)),
		filepath.Base(shardPartFile(output, 1)),
	}
	if err := e.finishNoMerge(files, int64(len(body0)+len(body1)), 2, 0, time.Now()); err != nil {
		t.Fatalf("finishNoMerge: %v", err)
	}

	if _, err := os.Stat(shardPartFile(output, 2)); !os.IsNotExist(err) {
		t.Errorf("stale part 2 was not removed: %v", err)
	}
	for _, name := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("current part %q was removed: %v", name, err)
		}
	}
	if _, err := os.Stat(output + ".manifest"); !os.IsNotExist(err) {
		t.Errorf("--no-merge must not write a manifest: %v", err)
	}
}

func TestFinishNoMergeDiscardsSetOnMissingShard(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	cfg := config.NewExportConfig()
	cfg.Output = output

	orig := common.Logger
	t.Cleanup(func() { common.Logger = orig })

	e := &Exporter{
		config:      cfg,
		sqlParser:   NewSQLParser(),
		stats:       common.NewStats(),
		stopMonitor: func() {},
	}
	for idx := range []int{0, 1} {
		if err := os.WriteFile(shardPartFile(output, idx), []byte("p"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{filepath.Base(shardPartFile(output, 0)), ""}
	if err := e.finishNoMerge(files, 2, 2, 0, time.Now()); err == nil {
		t.Fatal("finishNoMerge with a missing shard result must fail")
	}
	if parts := noMergePartFiles(output); len(parts) != 0 {
		t.Errorf("discarded run left parts behind: %v", parts)
	}
}

// TestExportShardStandaloneWritesHeader pins the difference between a merge
// shard (body only) and a no-merge part (a complete file with its own DEL
// header).
func TestExportShardStandaloneWritesHeader(t *testing.T) {
	f := &fakeShard{rows: 2, closed: make(chan struct{})}
	e := newFakeShardExporter(t, f)

	var out bytes.Buffer
	_, err := e.exportShard(context.Background(), 0, 0,
		&ShardInfo{
			Columns:   []string{"note"},
			Mins:      []interface{}{int64(1)},
			Maxs:      []interface{}{int64(9)},
			IsNumeric: []bool{true},
		},
		ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(2)}},
		[]string{"note"}, &out, true)
	if err != nil {
		t.Fatalf("exportShard standalone: %v", err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("standalone part has %d lines, want header + 2 rows:\n%s", len(lines), out.String())
	}
	if lines[0] != `"note"` {
		t.Errorf("first line = %q, want the DEL header", lines[0])
	}
}
