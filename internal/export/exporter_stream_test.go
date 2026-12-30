package export

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// testRunTag stands in for the decimal pid + Base36 second prefix a real export generates.
const testRunTag = "4242.1700000000"

// TestShardTempFileNameFormat pins the scratch naming contract:
// "<output>.<pid>.<sec36>.<idx>" for shards and "<...>.sum" for the
// single assembly staging file. The tag itself is produced by makeRunTag.
func TestShardTempFileNameFormat(t *testing.T) {
	if got, want := shardTempFile("/data/orders.del", "12345.tqusel", 3), "/data/orders.del.12345.tqusel.3"; got != want {
		t.Errorf("shardTempFile = %q, want %q", got, want)
	}
	if got, want := mergeSumFile("/data/orders.del", "12345.tqusel"), "/data/orders.del.12345.tqusel.sum"; got != want {
		t.Errorf("mergeSumFile = %q, want %q", got, want)
	}
}

// mergeTestExporter builds the minimal Exporter the merge needs: no database,
// because a parallel dump's header/footer are supplied by the merge itself.
func mergeTestExporter(t *testing.T, format string, noColNames bool) *Exporter {
	t.Helper()

	cfg := config.NewExportConfig()
	cfg.Output = filepath.Join(t.TempDir(), "out."+format)
	cfg.Format = format
	cfg.Query = "SELECT * FROM users"
	cfg.DelModifier.NoColNames = noColNames

	return &Exporter{config: cfg, sqlParser: NewSQLParser()}
}

// filledShardFile writes one shard's bytes to the temp file a worker would have
// produced, and returns its path.
func filledShardFile(t *testing.T, output string, idx int, content string) string {
	t.Helper()

	path := shardTempFile(output, testRunTag, idx)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write shard file: %v", err)
	}
	return path
}

func readOut(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	return string(b)
}

// TestMergeShardsSQLHasNoTableLocks pins the shape of a parallel SQL dump: the
// two shard bodies follow in order, with no LOCK/UNLOCK pair and no SET NAMES
// preamble. A parallel dump starts at the first INSERT, like a serial one.
func TestMergeShardsSQLHasNoTableLocks(t *testing.T) {
	e := mergeTestExporter(t, "sql", false)

	files := []string{
		filledShardFile(t, e.config.Output, 0, "INSERT INTO `users` (`id`) VALUES (1);\n"),
		filledShardFile(t, e.config.Output, 1, "INSERT INTO `users` (`id`) VALUES (2);\n"),
	}
	if err := e.mergeShardsToSum(files, []string{"id"}, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}

	out := readOut(t, e.config.Output)
	if strings.Contains(out, "LOCK TABLES") || strings.Contains(out, "UNLOCK TABLES") {
		t.Errorf("dump must not contain lock statements:\n%s", out)
	}
	if got := strings.Count(out, "SET NAMES"); got != 0 {
		t.Errorf("expected no SET NAMES preamble, got %d in:\n%s", got, out)
	}
	if !strings.HasPrefix(out, "INSERT INTO") {
		t.Errorf("parallel dump must lead with an INSERT, got:\n%s", out)
	}
	firstRow := strings.Index(out, "VALUES (1)")
	secondRow := strings.Index(out, "VALUES (2)")
	if !(firstRow >= 0 && firstRow < secondRow) {
		t.Errorf("unexpected statement order in:\n%s", out)
	}
}

func TestMergeShards_DelHeaderOnlyWhenColumnNamesRequested(t *testing.T) {
	cases := []struct {
		name       string
		noColNames bool
		wantHeader bool
	}{
		{"header written by default", false, true},
		{"header suppressed", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := mergeTestExporter(t, "del", c.noColNames)
			files := []string{
				filledShardFile(t, e.config.Output, 0, "1,\"a\"\n"),
				filledShardFile(t, e.config.Output, 1, "2,\"b\"\n"),
			}
			if err := e.mergeShardsToSum(files, []string{"id", "name"}, testRunTag); err != nil {
				t.Fatalf("mergeShardsToSum: %v", err)
			}
			out := readOut(t, e.config.Output)
			hasHeader := strings.HasPrefix(out, `"id","name"`)
			if hasHeader != c.wantHeader {
				t.Errorf("column header present = %v, want %v in:\n%s", hasHeader, c.wantHeader, out)
			}
			if !strings.Contains(out, `2,"b"`) {
				t.Errorf("second shard lost:\n%s", out)
			}
		})
	}
}

// Multiple shard files must land in the output contiguously and in order.
func TestMergeShards_KeepsShardBoundariesIntact(t *testing.T) {
	e := mergeTestExporter(t, "del", true)

	files := []string{
		filledShardFile(t, e.config.Output, 0, "AAAA1\nAAAA2\nAAAA3\n"),
		filledShardFile(t, e.config.Output, 1, "BBBB1\nBBBB2\nBBBB3\n"),
	}
	if err := e.mergeShardsToSum(files, []string{"id"}, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}

	want := "AAAA1\nAAAA2\nAAAA3\nBBBB1\nBBBB2\nBBBB3\n"
	if got := readOut(t, e.config.Output); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

// A missing shard must fail the merge and leave NO final output — a truncated
// dump wearing the final name is worse than none. All scratch files (shards and
// the sum staging file) must be cleaned up.
func TestMergeShards_FailureLeavesNoFinalOutput(t *testing.T) {
	e := mergeTestExporter(t, "del", true)

	existing := filledShardFile(t, e.config.Output, 0, "1,a\n")
	missing := shardTempFile(e.config.Output, testRunTag, 1) // never created
	if err := e.mergeShardsToSum([]string{existing, missing}, []string{"id"}, testRunTag); err == nil {
		t.Fatal("merge with a missing shard file must fail")
	}
	if _, err := os.Stat(e.config.Output); !os.IsNotExist(err) {
		t.Errorf("failed merge left a final output behind: %v", err)
	}
	if _, err := os.Stat(mergeSumFile(e.config.Output, testRunTag)); !os.IsNotExist(err) {
		t.Errorf("failed merge left a sum file behind: %v", err)
	}
}

// The merge logs a begin/done pair per shard, which is what lets an operator
// see which range was being assembled when a merge stalls or fails.
func TestMergeShards_LogsPerShard(t *testing.T) {
	e := mergeTestExporter(t, "del", true)
	files := []string{
		filledShardFile(t, e.config.Output, 0, "1,a\n"),
		filledShardFile(t, e.config.Output, 1, "2,b\n"),
	}

	orig := common.Logger
	t.Cleanup(func() { common.Logger = orig })
	var buf bytes.Buffer
	common.Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if err := e.mergeShardsToSum(files, []string{"id"}, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}

	logged := buf.String()
	for _, want := range []string{"shard merge begin", "shard merge done", "shard=0", "shard=1"} {
		if !strings.Contains(logged, want) {
			t.Errorf("merge log missing %q:\n%s", want, logged)
		}
	}
}

// Output order must be shard order (the order a single-threaded dump produces),
// not the order workers happened to finish writing.
func TestMergeShards_OutputOrderIsShardOrderNotFinishOrder(t *testing.T) {
	const shards = 4
	out := t.TempDir() + "/merged.del"
	e := mergeTestExporter(t, "del", true)
	e.config.Output = out

	files := make([]string, shards)
	var producers sync.WaitGroup
	for i := shards - 1; i >= 0; i-- {
		producers.Add(1)
		idx := i
		go func() {
			defer producers.Done()
			path := shardTempFile(out, testRunTag, idx)
			files[idx] = path
			body := strings.Repeat(fmt.Sprintf("S%d\n", idx), 200)
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Errorf("shard %d write: %v", idx, err)
			}
		}()
	}
	producers.Wait()

	if err := e.mergeShardsToSum(files, []string{"id"}, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}

	got := readOut(t, out)
	var want strings.Builder
	for i := 0; i < shards; i++ {
		want.WriteString(strings.Repeat(fmt.Sprintf("S%d\n", i), 200))
	}
	if got != want.String() {
		t.Fatalf("output is not in shard order:\n got prefix %q\nwant prefix %q", got[:min(len(got), 40)], want.String()[:40])
	}
}

// TestMergeShardsUncompressedParallel pins the parallel uncompressed merge:
// workers copy different shards into precomputed offsets with WriteAt at the
// same time, yet the assembled bytes still equal header + shards in order.
// Uneven sizes (including an empty shard and one larger than the per-worker
// copy buffer) exercise the offset arithmetic and multi-chunk copies.
func TestMergeShardsUncompressedParallel(t *testing.T) {
	e := mergeTestExporter(t, "del", false)
	e.config.Threads = 4
	columns := []string{"id", "name"}

	bodies := []string{
		"1,\"a\"\n",
		strings.Repeat("2,\"bbbbbbbbbb\"\n", 80000),
		"",
		"4,\"d\"\n",
		strings.Repeat("5,\"eeeeeeeeee\"\n", 12345),
		"6,\"f\"\n",
		"7,\"g\"\n",
	}
	files := make([]string, len(bodies))
	for i, body := range bodies {
		files[i] = filledShardFile(t, e.config.Output, i, body)
	}

	if err := e.mergeShardsToSum(files, columns, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}

	var header bytes.Buffer
	hw := NewDelWriter(&header, &e.config.DelModifier, true, nil)
	if err := hw.WriteHeader(columns); err != nil {
		t.Fatal(err)
	}
	if err := hw.Flush(); err != nil {
		t.Fatal(err)
	}
	want := header.String() + strings.Join(bodies, "")

	got, err := os.ReadFile(e.config.Output)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("parallel uncompressed merge = %d bytes, want %d bytes (content mismatch)", len(got), len(want))
	}

	scratch := append([]string{mergeSumFile(e.config.Output, testRunTag)}, files...)
	for _, f := range scratch {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("scratch file %q still present after merge: %v", f, err)
		}
	}
}

// A missing shard in the parallel path must abort the other workers, fail the
// merge, and leave neither a final output nor any scratch file behind.
func TestMergeShardsUncompressedParallelFailureCleansUp(t *testing.T) {
	e := mergeTestExporter(t, "del", true)
	e.config.Threads = 4
	const shards = 6
	files := make([]string, shards)
	for i := 0; i < shards; i++ {
		if i == 2 {
			files[i] = shardTempFile(e.config.Output, testRunTag, i) // never created
			continue
		}
		files[i] = filledShardFile(t, e.config.Output, i, strings.Repeat("row\n", 200000))
	}
	if err := e.mergeShardsToSum(files, []string{"id"}, testRunTag); err == nil {
		t.Fatal("merge with a missing shard file must fail")
	}
	if _, err := os.Stat(e.config.Output); !os.IsNotExist(err) {
		t.Errorf("failed merge left a final output behind: %v", err)
	}
	scratch := append([]string{mergeSumFile(e.config.Output, testRunTag)}, files...)
	for _, f := range scratch {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("failed merge left scratch file %q behind: %v", f, err)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestMergeShardsCleansScratch pins that shards and the sum staging file are all
// gone after a successful merge; only the target remains.
func TestMergeShardsCleansScratch(t *testing.T) {
	e := mergeTestExporter(t, "del", true)
	const shards = 5
	tempFiles := make([]string, shards)
	for i := 0; i < shards; i++ {
		tempFiles[i] = filledShardFile(t, e.config.Output, i, fmt.Sprintf("row-%d\n", i))
	}
	if err := e.mergeShardsToSum(tempFiles, []string{"id"}, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}
	var want strings.Builder
	for i := 0; i < shards; i++ {
		fmt.Fprintf(&want, "row-%d\n", i)
	}
	if got := readOut(t, e.config.Output); got != want.String() {
		t.Errorf("output = %q, want %q", got, want.String())
	}
	staged := append([]string{mergeSumFile(e.config.Output, testRunTag)}, tempFiles...)
	for _, f := range staged {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("scratch file %q still present after merge: %v", f, err)
		}
	}
}

// serialCompressedDump builds the reference bytes a --threads 1 export would
// produce for a DEL file: ONE 256 KiB bufio carries the header and every row,
// and flushes into a single compression frame. It mirrors exportSingle's
// DelWriter, which owns exactly one 256 KiB bufio and feeds header + rows into
// it continuously. The header is rendered to bytes first and then written into
// the same bufio as the rows — never flushed on its own — because s2/snappy
// picks block boundaries from the Write pattern. Rows are fed in small chunks
// so the bufio accumulates clean 256 KiB boundaries, as per-row writes do.
func serialCompressedDump(t *testing.T, codec string, columns []string, rows []string) []byte {
	t.Helper()

	cfg := config.NewExportConfig()
	cfg.Format = "del"
	cfg.Compress = codec
	var buf bytes.Buffer
	out, closeCompressor := newCompressor(&buf, cfg)

	// Render the header to bytes exactly as exportSingle's DelWriter does.
	var header bytes.Buffer
	hw := NewDelWriter(&header, &cfg.DelModifier, true, nil)
	if err := hw.WriteHeader(columns); err != nil {
		t.Fatal(err)
	}
	if err := hw.Flush(); err != nil {
		t.Fatal(err)
	}

	shared := bufio.NewWriterSize(out, shardBlockSize)
	if _, err := shared.Write(header.Bytes()); err != nil {
		t.Fatal(err)
	}
	data := []byte(strings.Join(rows, ""))
	for len(data) > 0 {
		n := min(len(data), 4*1024)
		if _, err := shared.Write(data[:n]); err != nil {
			t.Fatal(err)
		}
		data = data[n:]
	}
	if err := shared.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := closeCompressor(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestMergeShardsIsByteIdentical pins the core contract: a parallel dump —
// with or without compression — is byte-for-byte identical to what a serial
// --threads 1 export produces from the same rows.
func TestMergeShardsIsByteIdentical(t *testing.T) {
	const shards = 5
	rows := []string{
		"1,a\n", "2,b\n", "3,c\n", "4,d\n", "5,e\n",
	}
	columns := []string{"id", "name"}

	for _, codec := range []string{config.CompressionNone, config.CompressionZstd, config.CompressionSnappy} {
		t.Run(codec, func(t *testing.T) {
			want := serialCompressedDump(t, codec, columns, rows)

			e := mergeTestExporter(t, "del", false)
			e.config.Compress = codec
			tempFiles := make([]string, shards)
			for i := 0; i < shards; i++ {
				tempFiles[i] = filledShardFile(t, e.config.Output, i, rows[i])
			}
			if err := e.mergeShardsToSum(tempFiles, columns, testRunTag); err != nil {
				t.Fatalf("mergeShardsToSum: %v", err)
			}
			got, err := os.ReadFile(e.config.Output)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s parallel dump not byte-identical to serial:\n got %x\nwant %x", codec, got, want)
			}
		})
	}
}

// TestMergeShardsSnappyLargeIsByteIdentical is the regression for a real bug:
// s2's snappy-compatible writer chooses chunk boundaries from the Write pattern,
// so a header flushed on its own (a lone small Write) followed by 256 KiB
// writes produced different compressed bytes than feeding the identical stream
// through one 256 KiB bufio — i.e. --threads N differed from --threads 1 under
// --compress snappy. The data was large enough to span several 64 KiB snappy
// blocks, which is why the tiny rows in TestMergeShardsIsByteIdentical never
// caught it. Keep this test large; shrinking it can re-hide the bug.
func TestMergeShardsSnappyLargeIsByteIdentical(t *testing.T) {
	const shards = 5
	const rowsPerShard = 12000 // ~360 KiB/shard → >1 MiB total, many snappy blocks

	columns := []string{"id", "name", "amount"}
	allRows := make([]string, 0, shards*rowsPerShard)
	shardRows := make([]string, shards)
	for s := 0; s < shards; s++ {
		var sb strings.Builder
		for r := 0; r < rowsPerShard; r++ {
			id := s*rowsPerShard + r
			line := fmt.Sprintf("%d,item-%06d,12.34\n", id, id)
			sb.WriteString(line)
			allRows = append(allRows, line)
		}
		shardRows[s] = sb.String()
	}

	want := serialCompressedDump(t, config.CompressionSnappy, columns, allRows)

	e := mergeTestExporter(t, "del", false)
	e.config.Compress = config.CompressionSnappy
	tempFiles := make([]string, shards)
	for i := 0; i < shards; i++ {
		tempFiles[i] = filledShardFile(t, e.config.Output, i, shardRows[i])
	}
	if err := e.mergeShardsToSum(tempFiles, columns, testRunTag); err != nil {
		t.Fatalf("mergeShardsToSum: %v", err)
	}
	got, err := os.ReadFile(e.config.Output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("snappy parallel dump not byte-identical to serial: got %d bytes sha=%x, want %d bytes sha=%x",
			len(got), sha256Sum(got), len(want), sha256Sum(want))
	}
}

func sha256Sum(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

func TestParallelExportPipelineOptionNotice(t *testing.T) {
	untouched := config.NewExportConfig()
	if (&Exporter{config: untouched}).pipelineOptionsIgnoredByParallel() {
		t.Error("a run that left --batch-size and --pipeline-buffer at their defaults must not be told they are ignored")
	}

	widened := config.NewExportConfig()
	widened.BatchSize = 5000
	if !(&Exporter{config: widened}).pipelineOptionsIgnoredByParallel() {
		t.Error("--batch-size moved off its default is exactly what the notice exists for")
	}

	synced := config.NewExportConfig()
	synced.PipelineBuffer = 0
	if !(&Exporter{config: synced}).pipelineOptionsIgnoredByParallel() {
		t.Error("--pipeline-buffer 0 is a deliberate move and has to be reported too")
	}
}
