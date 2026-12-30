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

const testNoMergeRunTag = "12345.tqusak"

func TestMakeRunTagBase36(t *testing.T) {
	cases := []struct {
		pid     int
		unixSec int64
		want    string
	}{
		{12345, 1798625468, "12345.tqusak"},
		{1, 0, "1.0"},
		{0, 35, "0.z"},
		{4194304, 1798625468, "4194304.tqusak"},
	}
	for _, tc := range cases {
		if got := makeRunTag(tc.pid, tc.unixSec); got != tc.want {
			t.Errorf("makeRunTag(%d, %d) = %q, want %q", tc.pid, tc.unixSec, got, tc.want)
		}
	}
}

func TestNoMergeUsesSharedShardTempFileName(t *testing.T) {
	cases := []struct {
		output string
		runTag string
		idx    int
		want   string
	}{
		{"/data/orders.del", testNoMergeRunTag, 0, "/data/orders.del.12345.tqusak.0"},
		{"/data/orders.del", testNoMergeRunTag, 12, "/data/orders.del.12345.tqusak.12"},
		{"/data/archive.tar.sql", "7.42", 3, "/data/archive.tar.sql.7.42.3"},
		{"/data/orders", "7.42", 7, "/data/orders.7.42.7"},
	}
	for _, tc := range cases {
		if got := shardTempFile(tc.output, tc.runTag, tc.idx); got != tc.want {
			t.Errorf("shardTempFile(%q, %q, %d) = %q, want %q", tc.output, tc.runTag, tc.idx, got, tc.want)
		}
	}
}

func TestNoMergePartFilesFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	for _, name := range []string{
		"orders.del.12345.tqusak.2",
		"orders.del.12345.tqusak.10",
		"orders.del.12345.tqusak.0",
		"orders.del.4194304.tqusan.0",   // another run
		"orders.del.12345.1700000000.0", // legacy decimal run tag stays recognised
		"orders.del.part-notes",         // non-numeric suffix: not ours
		"orders.del.abc.tqusak.0",       // non-numeric pid: not ours
		"orders.del.12345.tqusak.x",     // non-numeric index: not ours
		"orders.del",                    // the default single-file target
		"other.del.12345.tqusak.0",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := noMergePartFiles(output, testNoMergeRunTag)
	want := []string{
		filepath.Join(dir, "orders.del.12345.tqusak.0"),
		filepath.Join(dir, "orders.del.12345.tqusak.10"),
		filepath.Join(dir, "orders.del.12345.tqusak.2"),
	}
	if len(got) != len(want) {
		t.Fatalf("noMergePartFiles(runTag) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("part[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if all := noMergePartFiles(output, ""); len(all) != 5 {
		t.Fatalf("noMergePartFiles(all) = %v, want 5 files", all)
	}
}

func TestExistingNoMergeOutputChecksParts(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	if existing, ok := existingNoMergeOutput(output); ok {
		t.Fatalf("empty dir reported existing output %q", existing)
	}

	part := shardTempFile(output, testNoMergeRunTag, 1)
	if err := os.WriteFile(part, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if existing, ok := existingNoMergeOutput(output); !ok || existing != part {
		t.Fatalf("existingNoMergeOutput = %q, %v; want %q, true", existing, ok, part)
	}
}

func TestRemoveNoMergeOutputsRemovesOnlyOwnRun(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	targets := []string{
		shardTempFile(output, testNoMergeRunTag, 0),
		shardTempFile(output, testNoMergeRunTag, 1),
	}
	for _, f := range targets {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	concurrent := shardTempFile(output, "4194304.tqusan", 0)
	if err := os.WriteFile(concurrent, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(dir, "orders.del.part-notes")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	removeNoMergeOutputs(output, testNoMergeRunTag)
	for _, f := range targets {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("cleanup left %q behind: %v", f, err)
		}
	}
	for _, f := range []string{concurrent, unrelated} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("cleanup removed an unrelated sibling %q: %v", f, err)
		}
	}
}

func TestFinishNoMergeKeepsOtherRunsAndWritesNoManifest(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "orders.del")
	cfg := config.NewExportConfig()
	cfg.Output = output
	cfg.Format = config.FormatDel
	cfg.Compress = config.CompressionZstd
	cfg.Threads = 3

	body0 := []byte("p0")
	body1 := []byte("p1-longer")
	files := []string{
		filepath.Base(shardTempFile(output, testNoMergeRunTag, 0)),
		filepath.Base(shardTempFile(output, testNoMergeRunTag, 1)),
	}
	for idx, body := range [][]byte{body0, body1} {
		if err := os.WriteFile(filepath.Join(dir, files[idx]), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := shardTempFile(output, "4194304.tqusan", 0)
	if err := os.WriteFile(other, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := common.Logger
	t.Cleanup(func() { common.Logger = orig })

	e := &Exporter{
		config:      cfg,
		sqlParser:   NewSQLParser(),
		stats:       common.NewStats(),
		stopMonitor: func() {},
	}
	if err := e.finishNoMerge(files, int64(len(body0)+len(body1)), 2, 0, time.Now(), testNoMergeRunTag); err != nil {
		t.Fatalf("finishNoMerge: %v", err)
	}

	for _, name := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("current part %q was removed: %v", name, err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("concurrent run's file was removed: %v", err)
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
		if err := os.WriteFile(shardTempFile(output, testNoMergeRunTag, idx), []byte("p"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := shardTempFile(output, "4194304.tqusan", 0)
	if err := os.WriteFile(other, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []string{filepath.Base(shardTempFile(output, testNoMergeRunTag, 0)), ""}
	if err := e.finishNoMerge(files, 2, 2, 0, time.Now(), testNoMergeRunTag); err == nil {
		t.Fatal("finishNoMerge with a missing shard result must fail")
	}
	if parts := noMergePartFiles(output, testNoMergeRunTag); len(parts) != 0 {
		t.Errorf("discarded run left parts behind: %v", parts)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("concurrent run's file was removed: %v", err)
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
