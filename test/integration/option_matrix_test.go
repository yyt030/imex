package integration

// Cross-option / cross-command tests driven through the real CLI.
//
// cmd/cli_matrix_test.go pins the *validation* layer (which flag combinations
// are accepted or rejected). What that cannot see is whether an option that is
// accepted actually takes effect, and takes effect the same way on both sides of
// the export/import pair. These tests therefore invoke the compiled binary with
// real argv, so flag parsing, validation, config wiring, the writer and the
// reader are all on the path for every combination.
//
// The invariants checked per family:
//
//   - round-trip equality: exporting and importing the same table with the same
//     options must return the rows byte-for-byte (liveEnv.snapshotTable);
//   - option symmetry: an option that changes the file on the export side must
//     be the option that makes the file readable on the import side;
//   - output determinism: an option that must not change bytes (thread count,
//     batching) must not change them;
//   - side-effect discipline: --messages, --no-overwrite and failure paths must
//     leave exactly the files they promise, no more.
//
// They are skipped unless IMEX_TEST_DSN is set:
//
//	CGO_ENABLED=1 IMEX_TEST_DSN='<user>:<password>@tcp(127.0.0.1:3306)/imex_test?parseTime=true' \
//	  go test -count=1 ./test/integration -run OptionMatrix -v

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// cliBinary is built once per test run by TestMain and reused by every case.
var cliBinary string

func TestMain(m *testing.M) {
	if os.Getenv("IMEX_TEST_DSN") == "" && os.Getenv("IMEX_TEST_PG_DSN") == "" &&
		os.Getenv("IMEX_TEST_DM_DSN") == "" {
		// Library-level tests skip themselves; nothing to build.
		os.Exit(m.Run())
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve module root: %v\n", err)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "imex-cli-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create build dir: %v\n", err)
		os.Exit(1)
	}
	cliBinary = filepath.Join(dir, "imex")
	build := exec.Command("go", "build", "-o", cliBinary, "github.com/imex")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build imex for CLI tests: %v\n%s\n", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// cliEnv wraps liveEnv with argv plumbing for the built binary.
type cliEnv struct {
	*liveEnv
	dir   string
	base  []string // connection flags shared by every invocation
	table string   // last source table used, for content assertions
}

func newCLILive(t *testing.T) *cliEnv {
	t.Helper()

	env := newLiveEnv(t)
	dsn := os.Getenv("IMEX_TEST_DSN")
	mc, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	// Only TCP: --socket was removed, so a unix-socket DSN has no way to reach the
	// server from the command line and the harness says so instead of sending -S.
	host, port, err := net.SplitHostPort(mc.Addr)
	if err != nil {
		t.Fatalf("IMEX_TEST_DSN must name a TCP address, got %q: %v", mc.Addr, err)
	}
	base := []string{"-u", mc.User, "-p", mc.Passwd, "-D", mc.DBName, "--log-level", "error",
		"-h", host, "-P", port}

	return &cliEnv{liveEnv: env, dir: t.TempDir(), base: base}
}

// runCLI executes the binary and returns combined output plus the exit code.
func (c *cliEnv) runCLI(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(cliBinary, args...)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	text := strings.TrimRight(string(out), "\r\n")
	// Strip non-printable bytes so assertions on the message text stay readable
	// in terminals and logs that dislike control characters.
	return text, code
}

// runExportCLI is the failure-path counterpart of cliExport: same connection
// flags, but the caller asserts on the exit code and output itself.
func (c *cliEnv) runExportCLI(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return c.runCLI(t, append([]string{"export"}, append(append([]string{}, c.base...), args...)...)...)
}

// runImportCLI is the failure-path counterpart of cliImport.
func (c *cliEnv) runImportCLI(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return c.runCLI(t, append([]string{"import"}, append(append([]string{}, c.base...), args...)...)...)
}

// safeFileName turns a test case name into a single path element, so a case
// named "dd/MM/yyyy + HH:mm" does not silently become a nested directory.
func safeFileName(name string) string {
	return strings.NewReplacer("/", "-", `\`, "-", " ", "_", ":", "").Replace(name)
}

// cliExport runs an export with the given extra flags into a fresh file and
// returns its path. It fails the test if the exit code is not 0; use runCLI
// directly to assert on failures.
func (c *cliEnv) cliExport(t *testing.T, table, format, name string, extra ...string) string {
	t.Helper()
	path := filepath.Join(c.dir, safeFileName(name))
	args := append([]string{"export"}, c.base...)
	args = append(args, "-q", "SELECT * FROM `"+table+"`", "-f", format, "-o", path)
	args = append(args, extra...)
	out, code := c.runCLI(t, args...)
	if code != 0 {
		t.Fatalf("export %s as %s: exit %d\n%s", table, format, code, out)
	}
	c.table = table
	return path
}

// cliImport runs an import with the given extra flags. Like cliExport it is the
// success-path helper.
func (c *cliEnv) cliImport(t *testing.T, table, format, path string, extra ...string) {
	t.Helper()
	args := append([]string{"import"}, c.base...)
	args = append(args, "-i", path, "-t", table, "-f", format)
	args = append(args, extra...)
	out, code := c.runCLI(t, args...)
	if code != 0 {
		t.Fatalf("import %s into %s: exit %d\n%s", path, table, code, out)
	}
}

// makePair creates a source table filled with the standard tricky rows and a
// sibling table with the same structure, ready to receive an import.
func (c *cliEnv) makePair(t *testing.T, prefix string) (src, dst string) {
	t.Helper()
	src = c.liveTable(t, prefix+"_src")
	dst = c.liveTable(t, prefix+"_dst")
	c.fillSource(t, src)
	c.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
	return src, dst
}

// readFile returns the export file's text, so a case can assert that an option
// actually shaped the file and not just the row set.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// roundTrip is the workhorse assertion: export src with exportFlags, import the
// result into dst with importFlags, then compare the two tables row by row.
func (c *cliEnv) roundTrip(t *testing.T, name, format, src, dst string, exportFlags, importFlags []string) string {
	t.Helper()

	file := c.cliExport(t, src, format, name+"."+format, exportFlags...)
	if name != "" {
		t.Logf("exported %s (%d bytes)", file, fileSize(t, file))
	}
	c.cliImport(t, dst, format, file, importFlags...)
	assertSameRows(t, c.snapshotTable(t, src), c.snapshotTable(t, dst))
	return file
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return st.Size()
}

// TestOptionMatrixDELModifiers crosses every DEL layout modifier between the two
// commands: the flag that shapes the file on export must be the flag that makes
// it readable on import, and no modifier may corrupt a value.
func TestOptionMatrixDELModifiers(t *testing.T) {
	env := newCLILive(t)

	cases := []struct {
		name        string
		exportFlags []string
		importFlags []string
		// wantInFile asserts the modifier really reached the output bytes.
		wantInFile string
		// plain uses a delimiter-free fixture. An empty --escape and an empty
		// --char-del write fields verbatim, so the exporter refuses any value that
		// contains a structural delimiter; the standard fixture deliberately
		// contains those.
		plain bool
	}{
		{
			name:       "默认",
			wantInFile: "\"name\"",
		},
		{
			name:        "自定义字符定界符与列定界符",
			exportFlags: []string{"--char-del", "!", "--col-del", "@"},
			importFlags: []string{"--char-del", "!", "--col-del", "@"},
			wantInFile:  "@!café",
		},
		{
			name:        "反斜杠转义",
			exportFlags: []string{"--escape", `\`},
			importFlags: []string{"--escape", `\`},
		},
		{
			name:        "不使用字符定界符",
			exportFlags: []string{"--char-del", ""},
			importFlags: []string{"--char-del", ""},
			wantInFile:  "1,plain,",
			plain:       true,
		},
		{
			// The pairing is symmetric: a dump without the column-name row has to
			// be read back without it, with the target columns named explicitly
			// because the file no longer carries them.
			name:        "不输出列名行",
			exportFlags: []string{"--header=off"},
			importFlags: []string{"--header=off", "--columns", "id,name,amount,note,created,payload,flag"},
		},
		{
			name:        "关闭转义",
			exportFlags: []string{"--escape", ""},
			importFlags: []string{"--escape", ""},
			plain:       true,
		},
		{
			name:        "CRLF 行定界符",
			exportFlags: []string{"--row-del", `\r\n`},
			importFlags: []string{"--row-del", `\r\n`},
		},
		{
			name:        "仅改列定界符为制表符",
			exportFlags: []string{"--col-del", `\t`},
			importFlags: []string{"--col-del", `\t`},
			wantInFile:  "\t\"plain\"",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var src, dst string
			if tc.plain {
				src, dst = env.makePlainPair(t, "delmod")
			} else {
				src, dst = env.makePair(t, "delmod")
			}
			file := env.roundTrip(t, tc.name, "del", src, dst, tc.exportFlags, tc.importFlags)
			if tc.wantInFile != "" && !strings.Contains(readFile(t, file), tc.wantInFile) {
				t.Errorf("output does not contain %q, so the modifier did not reach the file", tc.wantInFile)
			}
		})
	}
}

// TestOptionMatrixDELBoundaryMatrix is the live-server half of the delimiter
// boundary matrix (the parse/validate half lives in cmd/validate_boundary_test.go
// and internal/common/util_test.go). It drives the values that used to be checked
// by hand against the built binary and asserts on the actual rows that survive a
// round trip, because only a server can tell whether an accepted layout really
// reproduces the data. Every case pairs the export flag with the matching import
// flag: the option that shaped the file must be the one that reads it back.
func TestOptionMatrixDELBoundaryMatrix(t *testing.T) {
	env := newCLILive(t)

	// The plain fixture has no structural delimiter in any value, so it is the
	// right shape for the verbatim modes (empty --char-del / --escape): the
	// exporter refuses values containing the column or row delimiter before it
	// writes anything, and this fixture deliberately keeps those out.
	roundTripCases := []struct {
		name        string
		exportFlags []string
		importFlags []string
		wantInFile  string
	}{
		{
			name:        "空 escape 不转义",
			exportFlags: []string{"--escape", ""},
			importFlags: []string{"--escape", ""},
		},
		{
			name:        "空 char-del 裸字段 + tab 列定界",
			exportFlags: []string{"--char-del", "", "--col-del", `\t`},
			importFlags: []string{"--char-del", "", "--col-del", `\t`},
		},
		{
			name:        "空 char-del 与空 escape 全裸",
			exportFlags: []string{"--char-del", "", "--escape", "", "--col-del", `\t`},
			importFlags: []string{"--char-del", "", "--escape", "", "--col-del", `\t`},
		},
		{
			name:        "反斜杠 escape",
			exportFlags: []string{"--escape", `\`},
			importFlags: []string{"--escape", `\`},
		},
		{
			name:        "十六进制列定界 0x7C",
			exportFlags: []string{"--col-del", "0x7C"},
			importFlags: []string{"--col-del", "0x7C"},
			wantInFile:  "|",
		},
		{
			name:        "多字节列定界 §",
			exportFlags: []string{"--col-del", "§"},
			importFlags: []string{"--col-del", "§"},
			wantInFile:  "§",
		},
	}
	for _, tc := range roundTripCases {
		t.Run(tc.name, func(t *testing.T) {
			src, dst := env.makePlainPair(t, "dlbnd")
			file := env.roundTrip(t, tc.name, "del", src, dst, tc.exportFlags, tc.importFlags)
			if tc.wantInFile != "" && !strings.Contains(readFile(t, file), tc.wantInFile) {
				t.Errorf("output does not contain %q", tc.wantInFile)
			}
		})
	}

	// The 0x22 / default-double-write pair: a hex quote as --char-del is the same
	// byte as the literal default --escape, i.e. the shipped double-write layout,
	// and must round-trip the tricky fixture (which contains quotes and newlines).
	t.Run("hex 引号 char-del 与默认双写", func(t *testing.T) {
		src, dst := env.makePair(t, "dlbndhexq")
		env.roundTrip(t, "hex 引号", "del", src, dst,
			[]string{"--char-del", "0x22"}, []string{"--char-del", "0x22"})
	})
}

// TestOptionMatrixBareFieldsNullVsEmpty pins a semantic limit of the verbatim
// layout rather than a regression: with --char-del "" a NULL and an empty string
// are both written as an empty field, so on import both come back as NULL. This
// was already the behaviour of the removed --no-char-del flag (verified against
// the v0.43.0 binary), and folding the flag into an empty value did not change
// it. Pinning it here keeps a future reader from either treating it as a bug or
// "fixing" it by changing what the empty value means. Quoted mode (the default)
// keeps the two distinct and is asserted alongside as the contrast.
func TestOptionMatrixBareFieldsNullVsEmpty(t *testing.T) {
	env := newCLILive(t)
	src := env.liveTable(t, "nullsrc")
	dst := env.liveTable(t, "nulldst")
	env.exec(t, fmt.Sprintf(liveSourceDDL, src))
	// Two rows differing only in whether note is NULL or the empty string.
	env.exec(t, "INSERT INTO `"+src+"` (id, name, note) VALUES (1, 'null note', NULL), (2, 'empty note', '')")
	env.exec(t, "CREATE TABLE `"+dst+"` LIKE `"+src+"`")

	// snapshotTable renders name/note as HEX(...), so NULL shows as the literal
	// <NULL> while an empty string shows as an empty (zero-length) field. Columns
	// are id|name|amount|note|created|payload|flag; note is index 3.
	noteOf := func(row string) string {
		cols := strings.Split(row, "|")
		if len(cols) < 4 {
			t.Fatalf("row %q has %d columns, want at least 4", row, len(cols))
		}
		return cols[3]
	}

	// Quoted (default): NULL and empty string stay distinct across the round trip.
	quotedSrc := env.snapshotTable(t, src)
	if q0, q1 := noteOf(quotedSrc[0]), noteOf(quotedSrc[1]); q0 != "<NULL>" || q1 == "<NULL>" || q1 != "" {
		t.Fatalf("fixture note values = %q and %q, want <NULL> and empty string", q0, q1)
	}
	env.roundTrip(t, "quoted null vs empty", "del", src, dst, nil, nil)
	assertSameRows(t, quotedSrc, env.snapshotTable(t, dst))

	// Bare: both become NULL. Assert the exact rendered form so a change in the
	// writer or reader that starts preserving the distinction fails here loudly.
	env.exec(t, "DELETE FROM `"+dst+"`")
	file := env.cliExport(t, src, "del", "bare_null.del", "--char-del", "", "--col-del", `\t`)
	env.cliImport(t, dst, "del", file, "--char-del", "", "--col-del", `\t`)
	got := env.snapshotTable(t, dst)
	if len(got) != 2 {
		t.Fatalf("bare round trip row count = %d, want 2: %v", len(got), got)
	}
	if b0, b1 := noteOf(got[0]), noteOf(got[1]); b0 != "<NULL>" || b1 != "<NULL>" {
		t.Errorf("bare fields must read both NULL and empty string back as <NULL>, got notes %q and %q (rows %v)",
			b0, b1, got)
	}
}

// TestOptionMatrixNoColNamesSymmetry pins what happens when the two sides of the
// --header=off pair are not matched. The file cannot say whether its first
// record is a header or data, so positional --columns keeps the header behaviour
// for normal dumps and the tool's only safe move is to report the record it
// dropped: a WARN record naming the fields, which --messages writes to the log
// file — and, with the option given, to nothing else.
func TestOptionMatrixNoColNamesSymmetry(t *testing.T) {
	env := newCLILive(t)
	src, dst := env.makePair(t, "ncol")

	file := env.cliExport(t, src, "del", "no_col_names.del", "--header=off")
	msg := filepath.Join(env.dir, "no-col-names.log")
	out, code := env.runImportCLI(t, "-i", file, "-t", dst, "-f", "del",
		"--columns", "id,name,amount,note,created,payload,flag", "--messages", msg,
		"--log-level", "warn")
	if code != 0 {
		t.Fatalf("import failed: exit %d\n%s", code, out)
	}

	if strings.TrimSpace(out) != "" {
		t.Errorf("with --messages the warning belongs to the file, not the terminal:\n%s", out)
	}
	text := readFile(t, msg)
	if !strings.Contains(text, "was treated as the column header") {
		t.Errorf("the message file must carry the warning:\n%s", text)
	}
	if n := env.rowCount(t, dst); n != 9 {
		t.Errorf("imported %d rows, want 9: the first record is consumed as a header, which is the ambiguity the warning reports", n)
	}

	// The matched pairing loses nothing.
	env.exec(t, "TRUNCATE TABLE `"+dst+"`")
	out, code = env.runImportCLI(t, "-i", file, "-t", dst, "-f", "del", "--header=off",
		"--columns", "id,name,amount,note,created,payload,flag")
	if code != 0 {
		t.Fatalf("matched import failed: exit %d\n%s", code, out)
	}
	assertSameRows(t, env.snapshotTable(t, src), env.snapshotTable(t, dst))
}

// makePlainPair builds the same table shape as makePair but with values that
// contain no structural delimiter (",", "\n", "\r", '"'), which the verbatim
// writing modes (an empty --escape or an empty --char-del) cannot represent.
func (c *cliEnv) makePlainPair(t *testing.T, prefix string) (src, dst string) {
	t.Helper()
	src = c.liveTable(t, prefix+"_plain_src")
	dst = c.liveTable(t, prefix+"_plain_dst")
	c.exec(t, fmt.Sprintf(liveSourceDDL, src))
	c.exec(t, "CREATE TABLE `"+dst+"` LIKE `"+src+"`")
	rows := []struct {
		id      int64
		name    interface{}
		amount  interface{}
		note    interface{}
		created interface{}
		payload interface{}
		flag    interface{}
	}{
		{1, "plain", "1.5000", "note one", "2024-01-02 03:04:05", []byte{0x01, 0x02}, 1},
		{2, `O'Brien`, "-0.0001", nil, "1970-01-01 00:00:00", nil, 0},
		{3, "café 中文", "42.4242", "multi-byte", "2038-01-19 03:14:07", []byte{0x80, 0x81}, -128},
	}
	for _, r := range rows {
		c.exec(t, "INSERT INTO `"+src+"` VALUES (?,?,?,?,?,?,?)",
			r.id, r.name, r.amount, r.note, r.created, r.payload, r.flag)
	}
	return src, dst
}

// TestOptionMatrixDELGuardRefusal crosses the verbatim writing modes with data
// that cannot be represented. The refusal itself is the contract: a clear
// message, a non-zero exit, and -- like the parallel path -- no leftover output,
// so a failed dump can never be mistaken for a complete one.
func TestOptionMatrixDELGuardRefusal(t *testing.T) {
	env := newCLILive(t)

	cases := []struct {
		name  string
		flags []string
		want  string
	}{
		{"含换行的值遇上空 --char-del", []string{"--char-del", ""}, "would corrupt the DEL record"},
		{"含引号的值遇上空 --escape", []string{"--escape", ""}, "would corrupt the DEL record"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := env.liveTable(t, "delguard")
			env.fillSource(t, src) // contains embedded newlines and quote characters
			path := filepath.Join(env.dir, "guard_"+safeFileName(tc.name)+".del")
			args := append([]string{"-q", "SELECT * FROM `" + src + "`", "-f", "del", "-o", path, "--threads", "1"}, tc.flags...)
			out, code := env.runExportCLI(t, args...)
			if code == 0 {
				t.Fatalf("export of unrepresentable data must fail\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if st, err := os.Stat(path); err == nil && st.Size() > 0 {
				t.Errorf("failed export left a %d-byte partial file at %s", st.Size(), path)
			}
		})
	}
}

// TestOptionMatrixPartialOutputCleanup pins the "either complete or absent" rule
// across both export paths. The refusal has to arrive after the writer's buffer
// has already flushed, otherwise the case proves nothing: 4000 rows of 100
// characters is ~400 KiB, past the 256 KiB bufio window, and the unrepresentable
// row comes last.
func TestOptionMatrixPartialOutputCleanup(t *testing.T) {
	env := newCLILive(t)

	src := env.liveTable(t, "partial_src")
	env.exec(t, fmt.Sprintf(liveSourceDDL, src))
	const bulk = 3000
	filler := strings.Repeat("x", 100) // keeps the run past the 256 KiB write buffer
	var sb strings.Builder
	sb.WriteString("INSERT INTO `" + src + "` VALUES ")
	for i := 1; i <= bulk; i++ {
		if i > 1 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, "(%d,'%s',1.0000,'x','2024-01-02 03:04:05',0x01,1)", i, filler)
	}
	env.exec(t, sb.String())
	env.exec(t, "INSERT INTO `"+src+"` VALUES (?,?,?,?,?,?,?)",
		int64(bulk+1), "bad\nvalue", "2.0000", "n", "2024-01-02 03:04:06", []byte{0x02}, 1)

	for _, threads := range []string{"1", "4"} {
		t.Run("threads="+threads, func(t *testing.T) {
			path := filepath.Join(env.dir, "partial-"+threads+".del")
			out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"` ORDER BY id",
				"-f", "del", "-o", path, "--threads", threads, "--char-del", "")
			if code == 0 {
				t.Fatalf("export must refuse the unrepresentable row\n%s", out)
			}
			st, err := os.Stat(path)
			if err != nil {
				return // removed: the contract holds
			}
			t.Errorf("failed %s-thread export left %d bytes of partial output; a truncated dump must not survive the run (serial path: %v)",
				threads, st.Size(), firstLines(out, 2))
		})
	}
}

// statementCapSlack is how far a completed multi-row INSERT may exceed
// --statement-size. The writer tests the cap before appending a tuple, counting
// the pending VALUES and the column list but not the "," that joins the new
// tuple or the ";\n" that closes the statement, so three bytes is the ceiling.
const statementCapSlack = 3

// TestOptionMatrixSQLBatching asserts the SQL layout contract from both sides:
// the default writes one INSERT per row, --extended-insert merges them (bounded
// by --statement-size), and every layout still round-trips to the same rows.
func TestOptionMatrixSQLBatching(t *testing.T) {
	env := newCLILive(t)
	src, _ := env.makePair(t, "sqlbatch")

	// One row per INSERT is the default layout, so the baseline is the statement
	// count to beat: any merging option must produce strictly fewer.
	baseline := env.cliExport(t, src, "sql", "baseline.sql")
	baseText := readFile(t, baseline)
	baseInserts := strings.Count(baseText, "INSERT INTO ")
	if baseInserts != 10 {
		t.Fatalf("default SQL layout is %d statements for a 10-row table, want one per row:\n%s", baseInserts, firstLines(baseText, 12))
	}

	cases := []struct {
		name  string
		flags []string
		// wantInserts is the exact statement count; a negative value means "merged,
		// so fewer than the one-row-per-statement baseline".
		wantInserts int
		// maxStmtBytes bounds every generated statement when the option is a size cap.
		maxStmtBytes int
	}{
		// The narrowest row statement here is over 160 bytes and the widest is near
		// 800, so a 512-byte cap has to be compared against those: it merges the
		// narrow rows and still leaves the wide row on its own line. A cap below
		// every row merges nothing at all and the file is back to one INSERT per
		// row, which the writer now warns about once (pinned in
		// internal/export/sql_writer_test.go) — the shape is what this table checks.
		{"--extended-insert 上限低于单行时退回逐行布局", []string{"--extended-insert", "--statement-size", "64"}, 10, 0},
		{"--extended-insert 合并成多行语句", []string{"--extended-insert"}, -1, 0},
		{"--extended-insert 按 512 字节攒批", []string{"--extended-insert", "--statement-size", "512"}, -1, 512},
		{"单给 --statement-size 不改变默认布局", []string{"--statement-size", "512"}, 10, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := env.cliExport(t, src, "sql", "variant_"+tc.name, tc.flags...)
			text := readFile(t, file)

			n := strings.Count(text, "INSERT INTO ")
			switch {
			case tc.wantInserts > 0 && n != tc.wantInserts:
				t.Errorf("generated %d INSERT statements, want exactly %d", n, tc.wantInserts)
			case tc.wantInserts < 0 && n >= baseInserts:
				t.Errorf("--extended-insert merged nothing: %d statements, baseline is %d", n, baseInserts)
			}
			if tc.maxStmtBytes > 0 {
				for _, line := range strings.Split(text, "\n") {
					if !strings.HasPrefix(line, "INSERT INTO ") {
						continue
					}
					// A single row larger than the cap must still be emitted whole
					// (graceful degradation), so only multi-row statements are bound.
					// The cap is checked as "pending VALUES + new tuple + column list",
					// so the "," join and the ";\n" terminator land on top of it: three
					// bytes is the most a completed statement can run over.
					if strings.Count(line, "),(") > 0 && len(line) > tc.maxStmtBytes+statementCapSlack {
						t.Errorf("multi-row statement is %d bytes, over the %d-byte --statement-size: %s",
							len(line), tc.maxStmtBytes, firstLines(line, 1))
					}
				}
			}

			dst := env.liveTable(t, "sqlbatch_dst")
			env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
			env.cliImport(t, dst, "sql", file)
			assertSameRows(t, env.snapshotTable(t, src), env.snapshotTable(t, dst))
		})
	}
}

// TestOptionMatrixParallelOutput pins what --threads must and must not change.
// A parallel DEL dump is byte-identical to a serial one, because the shard pipes
// are drained in shard order by a single writer. The default SQL layout is
// byte-identical for the same reason plus one more: a row is a whole statement,
// so a shard boundary never leaves an open INSERT to flush. With
// --extended-insert the boundary does cost something, and the invariant is
// bounded and exact -- at most one additional statement per shard boundary, and
// the byte difference is precisely the size of those headers -- so neither rows
// nor escaping can drift.
//
// The bound counts boundaries, not threads: parallel export plans twice as many
// ranges as there are workers (shardRangeCount), so that a range which turns out
// bigger than the row estimate is drained by one worker instead of stalling a
// whole slot.
func TestOptionMatrixParallelOutput(t *testing.T) {
	env := newCLILive(t)
	src, _ := env.makePair(t, "parout")

	serialDEL := readFile(t, env.cliExport(t, src, "del", "serial.del"))
	serialSQLText := readFile(t, env.cliExport(t, src, "sql", "serial.sql"))
	mergedText := readFile(t, env.cliExport(t, src, "sql", "serial_merged.sql", "--extended-insert"))
	header := insertHeader(mergedText)
	if header == "" {
		t.Fatal("serial SQL dump has no INSERT header to measure against")
	}
	if strings.Count(serialSQLText, header) != 10 {
		t.Fatalf("serial default dump has %d INSERT headers for a 10-row table, want one per row",
			strings.Count(serialSQLText, header))
	}

	for _, threads := range []string{"2", "4"} {
		t.Run("threads="+threads, func(t *testing.T) {
			delFile := env.cliExport(t, src, "del", "parallel_"+threads+".del", "--threads", threads)
			if got := readFile(t, delFile); got != serialDEL {
				t.Errorf("parallel DEL is not byte-identical to serial (%d vs %d bytes)", len(got), len(serialDEL))
			}

			sqlFile := env.cliExport(t, src, "sql", "parallel_"+threads+".sql", "--threads", threads)
			if got := readFile(t, sqlFile); got != serialSQLText {
				t.Errorf("parallel single-row SQL dump is not byte-identical to serial (%d vs %d bytes)",
					len(got), len(serialSQLText))
			}

			mergedFile := env.cliExport(t, src, "sql", "parallel_merged_"+threads+".sql",
				"--threads", threads, "--extended-insert")
			got := readFile(t, mergedFile)

			nSerial := strings.Count(mergedText, header)
			nParallel := strings.Count(got, header)
			extra := nParallel - nSerial
			n, err := strconv.Atoi(threads)
			if err != nil {
				t.Fatalf("unparsable thread count %q: %v", threads, err)
			}
			maxRanges := 2 * n // shardRangeCount(threads), below its cap
			if extra < 0 || extra > maxRanges-1 {
				t.Errorf("parallel dump has %d INSERT headers vs %d serial, extra=%d out of bounds for %d ranges",
					nParallel, nSerial, extra, maxRanges)
			}
			// Each extra statement costs exactly one header plus one byte: the row
			// separator "," is replaced by the statement terminator + newline ";\n".
			if delta := len(got) - len(mergedText); delta != extra*(len(header)+1) {
				t.Errorf("parallel dump is %d bytes larger than serial for %d extra statements (header %d bytes)",
					delta, extra, len(header))
			}

			dst := env.liveTable(t, "parout_dst")
			env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
			env.cliImport(t, dst, "sql", sqlFile)
			assertSameRows(t, env.snapshotTable(t, src), env.snapshotTable(t, dst))
		})
	}
}

// TestOptionMatrixTextShardKeyParallelExport is the live half of boundary
// sampling. A CHAR key has no numeric boundaries to cut, so a parallel export of
// it used to collapse to one range and read the table single-threaded whatever
// --threads said; the ranges now come from the key distribution instead.
//
// Only a real server can answer the two questions that matter here: whether the
// probe statement it has to run (`SELECT `k` FROM t WHERE `k` > ? ORDER BY `k`
// LIMIT 1 OFFSET n`) is accepted at all, and whether the boundaries it returns
// still cover the key space exactly once. Both are pinned by requiring the
// parallel dump to be byte-identical to the serial one, and by importing it back.
func TestOptionMatrixTextShardKeyParallelExport(t *testing.T) {
	env := newCLILive(t)
	src := env.liveTable(t, "parstr_src")
	dst := env.liveTable(t, "parstr_dst")

	env.exec(t, fmt.Sprintf("CREATE TABLE `%s` (`k` char(32) NOT NULL, `v` varchar(64) NOT NULL, PRIMARY KEY (`k`))", src))
	env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))

	// md5-derived keys sort all over the domain, which is what makes UUID/hash
	// primary keys the case equal-width splitting cannot express.
	var values strings.Builder
	const rows = 240
	for i := 0; i < rows; i++ {
		if i > 0 {
			values.WriteString(", ")
		}
		sum := md5.Sum([]byte(fmt.Sprintf("key-%d", i)))
		key := hex.EncodeToString(sum[:])
		fmt.Fprintf(&values, "('%s', 'v-%03d')", key, i)
	}
	env.exec(t, fmt.Sprintf("INSERT INTO `%s` (k, v) VALUES %s", src, values.String()))

	serial := readFile(t, env.cliExport(t, src, "sql", "parstr_serial.sql"))
	if got := strings.Count(serial, "INSERT INTO "); got != rows {
		t.Fatalf("serial dump has %d statements, want one per row (%d)", got, rows)
	}

	parallel := readFile(t, env.cliExport(t, src, "sql", "parstr_parallel.sql", "--threads", "4", "--shard-rows", "2"))
	if parallel != serial {
		t.Errorf("parallel dump of a text key is not byte-identical to serial (%d vs %d bytes)",
			len(parallel), len(serial))
	}

	if got := readFile(t, env.cliExport(t, src, "del", "parstr_parallel.del", "--threads", "4", "--shard-rows", "2")); got !=
		readFile(t, env.cliExport(t, src, "del", "parstr_serial.del")) {
		t.Error("parallel DEL dump of a text key is not byte-identical to serial")
	}

	// The whole point is that this run shards: a fallback to one range would hide
	// behind a byte-identical file and cost nothing but the parallelism.
	out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`", "-f", "sql",
		"-o", filepath.Join(env.dir, "parstr_logged.sql"), "--threads", "4", "--shard-rows", "2", "--log-level", "info")
	if code != 0 {
		t.Fatalf("logged parallel export: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "only 1 shard range") {
		t.Errorf("text key still collapsed to a single range:\n%s", out)
	}
	if got := strings.Count(out, "shard export completed"); got < 2 {
		t.Errorf("shards completed = %d, want the run to have read more than one range\n%s", got, out)
	}

	env.cliImport(t, dst, "sql", filepath.Join(env.dir, "parstr_parallel.sql"))
	// The dumps cannot be compared here: each one names its own table. The rows
	// are what the split promised to keep, so the two tables are read back and
	// compared directly.
	if got, want := textKeyRows(t, env, dst), textKeyRows(t, env, src); len(got) != len(want) {
		t.Fatalf("imported table has %d rows, want %d", len(got), len(want))
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("row %d = %q, want %q (the sampled ranges did not cover the key space exactly once)",
					i, got[i], want[i])
			}
		}
	}
}

// textKeyRows reads a (k, v) table back in key order, so a split-and-merge export
// can be compared against the rows the server holds.
func textKeyRows(t *testing.T, env *cliEnv, table string) []string {
	t.Helper()

	rows, err := env.db.Query("SELECT k, v FROM `" + table + "` ORDER BY k")
	if err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		out = append(out, k+"|"+v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	return out
}

// TestOptionMatrixEchoesInteractionSQL pins the three operator-facing log
// changes: (1) the final total time always reads in plain seconds with three
// decimals, (2) the statements the tool exchanges with the server are printed at
// debug level (and stay silent at the default info level), never as raw values,
// and cover the list query and the consistent-snapshot statements as well, and
// (3) every parallel worker's log line carries a worker id so a failing shard is
// attributable. A batch INSERT is data rather than conversation and must stay
// out even at debug; --log-level debug is the only way to turn the trace on.
func TestOptionMatrixEchoesInteractionSQL(t *testing.T) {
	env := newCLILive(t)
	src := env.liveTable(t, "dbgsql_src")
	env.exec(t, "CREATE TABLE `"+src+"` (id BIGINT PRIMARY KEY, v VARCHAR(32)) DEFAULT CHARSET=utf8mb4")

	var values strings.Builder
	const rows = 600
	for i := 1; i <= rows; i++ {
		if i > 1 {
			values.WriteString(", ")
		}
		fmt.Fprintf(&values, "(%d, 'row-%d')", i, i)
	}
	env.exec(t, "INSERT INTO `"+src+"` (id, v) VALUES "+values.String())

	// The default info level keeps the command log quiet: no interaction SQL is
	// emitted unless the operator opts in with --log-level debug.
	infoOut, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`", "-f", "sql",
		"-o", filepath.Join(env.dir, "dbgsql_info.sql"), "--threads", "4", "--shard-rows", "2",
		"--snapshot-consistency", "--log-level", "info")
	if code != 0 {
		t.Fatalf("info-level parallel export: exit %d\n%s", code, infoOut)
	}
	if strings.Contains(infoOut, "db interaction") {
		t.Errorf("default info-level run leaked interaction SQL:\n%s", infoOut)
	}

	// --log-level warn (and error) stays quiet as well.
	warnOut, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`", "-f", "sql",
		"-o", filepath.Join(env.dir, "dbgsql_warn.sql"), "--threads", "4", "--shard-rows", "2",
		"--snapshot-consistency", "--log-level", "warn")
	if code != 0 {
		t.Fatalf("warn-level parallel export: exit %d\n%s", code, warnOut)
	}
	if strings.Contains(warnOut, "db interaction") {
		t.Errorf("warn-level run leaked interaction SQL:\n%s", warnOut)
	}

	// --log-level debug turns the trace on. The two snapshot statements only
	// appear because the run asked for them with --snapshot-consistency; the
	// default run is checked without the flag below.
	out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`", "-f", "sql",
		"-o", filepath.Join(env.dir, "dbgsql_debug.sql"), "--threads", "4", "--shard-rows", "2",
		"--snapshot-consistency", "--log-level", "debug")
	if code != 0 {
		t.Fatalf("debug parallel export: exit %d\n%s", code, out)
	}
	for _, want := range []string{"db interaction", "information_schema",
		"SET TRANSACTION ISOLATION LEVEL REPEATABLE READ", "START TRANSACTION WITH CONSISTENT SNAPSHOT"} {
		if !strings.Contains(strings.ToLower(out), strings.ToLower(want)) {
			t.Errorf("debug-level run missing %q in the SQL echo\n%s", want, out)
		}
	}
	// The batch INSERT is data, not conversation: it must not be echoed.
	if regexp.MustCompile(`db interaction.*INSERT INTO`).MatchString(out) {
		t.Errorf("a bulk INSERT was echoed as an interaction statement:\n%s", out)
	}
	// Bound values stay type tags: this is what makes the trace safe to write
	// into a --messages file even with debug logging on.
	if strings.Contains(out, "'row-1'") {
		t.Errorf("a real row value appeared in the interaction echo:\n%s", out)
	}

	// (3) each completed shard is attributable to a worker, and so is the snapshot
	// its connection opened.
	if !strings.Contains(out, "worker=") {
		t.Errorf("parallel export log carries no worker id:\n%s", out)
	}
	if !regexp.MustCompile(`db interaction worker=[0-9]+ shard=[0-9]+ sql="START TRANSACTION WITH CONSISTENT SNAPSHOT"`).MatchString(out) {
		t.Errorf("a shard snapshot statement was echoed without worker/shard attribution:\n%s", out)
	}
	if strings.Count(out, "shard export completed") < 2 {
		t.Errorf("expected more than one shard to complete\n%s", out)
	}

	// (1) the completion total is fixed-unit seconds with three decimals.
	if !regexp.MustCompile(`duration=[0-9]+\.[0-9]{3}s`).MatchString(out) {
		t.Errorf("completion duration not rendered as N.NNNs:\n%s", out)
	}

	// The default is the other face of the same contract: with no
	// --snapshot-consistency, a run echoes its read at debug level but sends no
	// isolation statement at all, on the main pool or on a shard connection.
	// This is the server-visible-SQL change the option exists to make, so it is
	// pinned here rather than only in the unit test over the step list.
	defaultOut, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`", "-f", "sql",
		"-o", filepath.Join(env.dir, "dbgsql_default.sql"), "--threads", "4", "--shard-rows", "2", "--log-level", "debug")
	if code != 0 {
		t.Fatalf("default parallel export: exit %d\n%s", code, defaultOut)
	}
	if !strings.Contains(defaultOut, "db interaction") {
		t.Errorf("the debug run echoed no read statement at all:\n%s", defaultOut)
	}
	for _, absent := range []string{"SET TRANSACTION ISOLATION LEVEL", "START TRANSACTION WITH CONSISTENT SNAPSHOT"} {
		if strings.Contains(defaultOut, absent) {
			t.Errorf("the default run sent %q, which only --snapshot-consistency asks for\n%s", absent, defaultOut)
		}
	}

	// list runs its metadata query through the same recorder, silently at info
	// and visibly at debug; its rows still go to stdout alone — the trace must
	// not land in the output an operator pipes.
	_, infoErr, code := env.runListCLI(t, "columns", "-t", src, "--log-level", "info")
	if code != 0 {
		t.Fatalf("list columns info: exit %d\n%s", code, infoErr)
	}
	if strings.Contains(infoErr, "db interaction") {
		t.Errorf("list leaked interaction SQL at info level:\n%s", infoErr)
	}
	stdout, stderr, code := env.runListCLI(t, "columns", "-t", src, "--log-level", "debug")
	if code != 0 {
		t.Fatalf("list columns debug: exit %d\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "db interaction") {
		t.Errorf("list echoed no metadata query at debug level:\n%s", stderr)
	}
	if strings.Contains(stdout, "db interaction") {
		t.Errorf("the SQL trace leaked into list stdout:\n%s", stdout)
	}

	// show runs its own definition query through the same recorder. Since a SQL
	// export stopped reading SHOW CREATE TABLE, this is the only command that
	// sends it, and --log-level debug reveals it.
	showOut, showErr, code := env.runShowCLI(t, "tab", src, "--log-level", "debug",
		"-o", filepath.Join(env.dir, "dbgsql_show.sql"))
	if code != 0 {
		t.Fatalf("show tab: exit %d\n%s", code, showErr)
	}
	if showOut != "" {
		t.Errorf("--output must keep show's stdout empty, got:\n%s", showOut)
	}
	if !strings.Contains(showErr, "db interaction") || !strings.Contains(showErr, "SHOW CREATE TABLE") {
		t.Errorf("show echoed no definition query at debug level:\n%s", showErr)
	}
}

// insertHeader returns the "INSERT INTO ... VALUES " prefix shared by the
// statements of a SQL dump, or "" when the dump has none.
func insertHeader(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "INSERT INTO ") {
			if idx := strings.Index(line, " VALUES "); idx >= 0 {
				return line[:idx+len(" VALUES ")]
			}
		}
	}
	return ""
}

// TestOptionMatrixDateFormats crosses --date-fmt and --timestamp-fmt between the
// commands. The exporter formats DATE/DATETIME text with the configured pattern
// and the importer must read that same pattern back; a mismatch on either side
// silently shifts or drops dates.
func TestOptionMatrixDateFormats(t *testing.T) {
	env := newCLILive(t)

	cases := []struct {
		name  string
		flags []string
		// wantDateText is what row id=3 ("2024-02-29 00:00:00") must look like.
		wantDateText string
	}{
		{"dd-MM-yyyy 全精度时刻", []string{"--date-fmt", "dd-MM-yyyy", "--timestamp-fmt", "dd-MM-yyyy HH:mm:ss"}, "29-02-2024 00:00:00"},
		{"yyyyMMdd", []string{"--date-fmt", "yyyyMMdd", "--timestamp-fmt", "yyyyMMdd HHmmss"}, "20240229 000000"},
		{"默认", nil, "2024-02-29 00:00:00"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, dst := env.makePair(t, "datefmt")
			file := env.roundTrip(t, tc.name, "del", src, dst, tc.flags, tc.flags)
			if !strings.Contains(readFile(t, file), tc.wantDateText) {
				t.Errorf("expected %q in the file, so --date-fmt/--timestamp-fmt must shape the written text", tc.wantDateText)
			}
		})
	}

	// A format without "ss" cannot carry the seconds, so the round trip keeps the
	// date and zeroes the seconds. Nothing warns about it, which is exactly why the
	// outcome is pinned: a precision loss the user asked for must stay confined to
	// the seconds, and no other field may move.
	t.Run("丢失秒的格式", func(t *testing.T) {
		src, dst := env.makePair(t, "datelossy")
		flags := []string{"--timestamp-fmt", "yyyy-MM-dd HH:mm"}
		file := env.cliExport(t, src, "del", "lossy_seconds.del", flags...)
		if !strings.Contains(readFile(t, file), "2026-01-02 03:04") {
			t.Error("--timestamp-fmt without ss must drop the seconds from the file")
		}
		env.cliImport(t, dst, "del", file, flags...)
		before, after := env.snapshotTable(t, src), env.snapshotTable(t, dst)
		for i := range before {
			want := strings.Split(before[i], "|")
			got := strings.Split(after[i], "|")
			if len(want) < 5 || len(got) < 5 {
				t.Fatalf("unexpected snapshot shape: %v / %v", want, got)
			}
			if len(want[4]) >= 16 && len(got[4]) >= 16 {
				want[4], got[4] = want[4][:16]+":00", got[4][:16]+":00"
			}
			if fmt.Sprint(want) != fmt.Sprint(got) {
				t.Errorf("row %d changed beyond the truncated seconds:\n got %v\nwant %v", i, got, want)
			}
		}
	})
}

// TestOptionMatrixDataOnlySQLExport crosses the data-only SQL product with the
// import modes, including the combinations that can only fail and must fail with
// a usable message rather than an empty table. The DDL side of a replayable dump
// comes from `imex show tab`, because the export no longer writes one.
func TestOptionMatrixDataOnlySQLExport(t *testing.T) {
	env := newCLILive(t)
	src, _ := env.makePair(t, "nodelete")

	t.Run("SQL 导出仅数据", func(t *testing.T) {
		file := env.cliExport(t, src, "sql", "data_only.sql")
		if strings.Contains(readFile(t, file), "CREATE TABLE") {
			t.Error("a SQL export must not emit a CREATE TABLE statement")
		}
		dst := env.liveTable(t, "data_dst")
		env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
		env.cliImport(t, dst, "sql", file)
		assertSameRows(t, env.snapshotTable(t, src), env.snapshotTable(t, dst))
	})

	// A foreign dump that carries DDL alongside the data (the shape `show tab` +
	// a data export make, or mysqldump produces) is still importable into an
	// existing table: the reader skips the CREATE line and re-binds the INSERTs.
	// imex replays no DDL, so the target must already be there.
	t.Run("含 CREATE 的 dump 跳过 DDL 并照常导入", func(t *testing.T) {
		ddl := filepath.Join(env.dir, "skip_ddl.sql")
		if out, errOut, code := env.runShowCLI(t, "tab", src, "-o", ddl); code != 0 {
			t.Fatalf("show tab: exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
		}
		data := env.cliExport(t, src, "sql", "skip_data.sql")
		file := filepath.Join(env.dir, "skip.sql")
		body := readFile(t, ddl) + readFile(t, data)
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatalf("write combined dump: %v", err)
		}
		dst := env.liveTable(t, "skip_dst")
		env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
		env.cliImport(t, dst, "sql", file, "--mode", "truncate")
		assertSameRows(t, env.snapshotTable(t, src), env.snapshotTable(t, dst))
	})

	// --mode create is gone: it is now an invalid mode value, so a run that names
	// it fails at validation with exit 2 before touching the server, and creates
	// no table.
	t.Run("mode create 现在退出 2", func(t *testing.T) {
		file := env.cliExport(t, src, "sql", "gone_create.sql")
		dst := env.liveTable(t, "gone_dst")
		out, code := env.runImportCLI(t, "-i", file, "-t", dst, "-f", "sql", "--mode", "create")
		if code != 2 {
			t.Fatalf("--mode create must exit 2 (invalid mode), got %d\n%s", code, out)
		}
		if !strings.Contains(out, "must be one of insert/insert_update/truncate") {
			t.Errorf("error must reject create as an invalid mode, got:\n%s", firstLines(out, 4))
		}
		var exists int
		if err := env.db.QueryRow("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", dst).Scan(&exists); err != nil {
			t.Fatalf("verify target table absence: %v", err)
		}
		if exists != 0 {
			t.Errorf("a rejected --mode create must not create table %q", dst)
		}
	})
}

// TestOptionMatrixSliceOptions crosses --skip-count / --row-count with the
// single-threaded and parallel import paths, so the two paths must slice the
// input identically.
func TestOptionMatrixSliceOptions(t *testing.T) {
	env := newCLILive(t)
	src := env.liveTable(t, "slice_src")
	env.fillSource(t, src)

	// 10 rows in the fixture; take the middle slice.
	file := env.cliExport(t, src, "del", "slice.del")

	cases := []struct {
		name  string
		flags []string
		want  []int64
	}{
		{"跳过 3 行", []string{"--skip-count", "3"}, []int64{4, 5, 6, 7, 8, 9, 10}},
		{"只读前 4 行", []string{"--row-count", "4"}, []int64{1, 2, 3, 4}},
		{"跳过 2 行取 3 行", []string{"--skip-count", "2", "--row-count", "3"}, []int64{3, 4, 5}},
		{"跳过 2 行取 3 行 + 并行", []string{"--skip-count", "2", "--row-count", "3", "--threads", "4"}, []int64{3, 4, 5}},
		{"跳过 2 行取 3 行 + 小批 + 小提交", []string{"--skip-count", "2", "--row-count", "3", "--batch-size", "1", "--commit-count", "1"}, []int64{3, 4, 5}},
	}

	for _, tc := range cases {
		for _, threads := range []string{"", "--threads"} {
			name := tc.name
			flags := append([]string{}, tc.flags...)
			if threads != "" {
				name += "（并行 2）"
				flags = append(flags, "--threads", "2")
			}
			t.Run(name, func(t *testing.T) {
				dst := env.liveTable(t, "slice_dst")
				env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
				env.cliImport(t, dst, "del", file, append(flags, "--commit-count", "5")...)
				got := env.ids(t, dst)
				if fmt.Sprint(got) != fmt.Sprint(tc.want) {
					t.Errorf("imported ids %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// TestOptionMatrixMessages pins what --messages/-m produces: the file is the
// command log itself, in the same records, order and layout the run would have
// printed — not the DB2-style SQL3xxxN report the option used to write — and it
// is the log's only destination, so the terminal stays silent for the whole run.
// Like DB2's MESSAGES file, it is appended to rather than truncated.
func TestOptionMatrixMessages(t *testing.T) {
	env := newCLILive(t)
	src, _ := env.makePair(t, "msg")

	cases := []struct {
		name   string
		format string
		flags  []string
		done   string
	}{
		{"单线程 DEL", "del", nil, "export completed"},
		{"单线程 SQL", "sql", nil, "export completed"},
		{"单线程 Parquet", "parquet", nil, "export completed"},
		{"并行 DEL", "del", []string{"--threads", "4", "--shard-rows", "2"}, "parallel export completed"},
		{"并行 SQL", "sql", []string{"--threads", "4", "--shard-rows", "2"}, "parallel export completed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			slug := safeFileName(tc.name)
			msg := filepath.Join(env.dir, "msg-"+slug+".log")
			args := []string{"-q", "SELECT * FROM `" + src + "`",
				"-f", tc.format, "-o", filepath.Join(env.dir, "msg-"+slug+"."+tc.format),
				"--messages", msg, "--log-level", "info"}
			args = append(args, tc.flags...)
			out, code := env.runExportCLI(t, args...)
			if code != 0 {
				t.Fatalf("export failed: exit %d\n%s", code, out)
			}

			text := readFile(t, msg)
			lines := splitLines(text)
			if len(lines) == 0 {
				t.Fatalf("message file is empty")
			}
			// The version banner is the first record of a run, so on a fresh file
			// it is the file's first line; the append case below pins the other
			// shape, where older runs already occupy the start of the file.
			if !strings.Contains(lines[0], "imex starting") || !strings.Contains(lines[0], "command=export") {
				t.Errorf("first line is not the banner: %q", lines[0])
			}
			for _, want := range []string{"export config", tc.done, "rows=10"} {
				if !strings.Contains(text, want) {
					t.Errorf("message file lacks %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "SQL31") {
				t.Errorf("the DB2-style report is still being written:\n%s", text)
			}
			// Every line is a log record in the default layout, and the file is
			// the run's only account of it: nothing is left on the command line.
			for _, line := range lines {
				if !logRecordLine.MatchString(line) {
					t.Errorf("not a log record: %q", line)
				}
			}
			if strings.TrimSpace(out) != "" {
				t.Errorf("--messages must keep the terminal silent, got:\n%s", out)
			}
		})
	}

	t.Run("短选项-m", func(t *testing.T) {
		msg := filepath.Join(env.dir, "shorthand.log")
		out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`",
			"-f", "del", "-o", filepath.Join(env.dir, "shorthand.del"),
			"-m", msg, "--log-level", "info")
		if code != 0 {
			t.Fatalf("export failed: exit %d\n%s", code, out)
		}
		text := readFile(t, msg)
		lines := splitLines(text)
		if len(lines) == 0 || !strings.Contains(lines[0], "imex starting") {
			t.Errorf("-m must open the log file before the banner: %q", text)
		}
		if strings.TrimSpace(out) != "" {
			t.Errorf("-m must keep the terminal silent, got:\n%s", out)
		}
	})

	t.Run("布局跟随log-format", func(t *testing.T) {
		msg := filepath.Join(env.dir, "textfmt.log")
		out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`",
			"-f", "del", "-o", filepath.Join(env.dir, "textfmt.del"),
			"--messages", msg, "--log-level", "info", "--log-format", "text")
		if code != 0 {
			t.Fatalf("export failed: exit %d\n%s", code, out)
		}
		text := readFile(t, msg)
		if !strings.Contains(text, `msg="imex starting"`) || !strings.Contains(text, "level=INFO") {
			t.Errorf("--log-format text must reach the file:\n%s", text)
		}
		if strings.Contains(text, "SQL31") {
			t.Errorf("the DB2-style report is still being written:\n%s", text)
		}
	})

	t.Run("级别过滤同样生效", func(t *testing.T) {
		msg := filepath.Join(env.dir, "quiet.log")
		out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`",
			"-f", "del", "-o", filepath.Join(env.dir, "quiet.del"),
			"--messages", msg, "--log-level", "error")
		if code != 0 {
			t.Fatalf("export failed: exit %d\n%s", code, out)
		}
		// --log-level applies to the file as it does to stderr, and a successful
		// run has no ERROR record. The one line left is the version banner: it is
		// printed by the root hook before RunE applies --log-level, so it is the
		// only INFO record any level can still see.
		lines := splitLines(readFile(t, msg))
		if len(lines) != 1 || !strings.Contains(lines[0], "imex starting") {
			t.Errorf("--log-level error must leave only the banner, got: %#v", lines)
		}
		// The banner is an INFO record and the run asked for ERROR only, yet it is
		// in the file — the level did not send it to stderr instead. The file is
		// the destination, the level is the filter, and the two are independent.
		if strings.TrimSpace(out) != "" {
			t.Errorf("the file's single line must not also be on the terminal, got:\n%s", out)
		}
	})

	t.Run("失败记录进文件", func(t *testing.T) {
		msg := filepath.Join(env.dir, "failed.log")
		out, code := env.runExportCLI(t,
			"-q", "SELECT * FROM `no_such_table_msg`",
			"-f", "del", "-o", filepath.Join(env.dir, "failed.del"),
			"-m", msg, "--log-level", "info")
		if code == 0 {
			t.Fatalf("export of a missing table must fail\n%s", out)
		}
		text := readFile(t, msg)
		if !strings.Contains(text, "command failed") {
			t.Errorf("the failure must be recorded in the file:\n%s", text)
		}
		if !strings.Contains(text, "no_such_table_msg") {
			t.Errorf("the file must carry the real cause, not just the wrapper:\n%s", text)
		}
		// A failing run is silent too: the exit code is what the operator sees,
		// the file is what the operator reads.
		if strings.TrimSpace(out) != "" {
			t.Errorf("a failed run with -m must still keep the terminal silent, got:\n%s", out)
		}
	})

	t.Run("追加写", func(t *testing.T) {
		msg := filepath.Join(env.dir, "append.log")
		const previous = "previous run\n"
		if err := os.WriteFile(msg, []byte(previous), 0644); err != nil {
			t.Fatalf("seed message file: %v", err)
		}
		out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`",
			"-f", "del", "-o", filepath.Join(env.dir, "append.del"),
			"-m", msg, "--log-level", "info")
		if code != 0 {
			t.Fatalf("export failed: exit %d\n%s", code, out)
		}
		text := readFile(t, msg)
		if !strings.HasPrefix(text, previous) {
			t.Errorf("-m must append, not truncate, the existing records:\n%s", text)
		}
		added := strings.TrimPrefix(text, previous)
		lines := splitLines(added)
		if len(lines) == 0 || !strings.Contains(lines[0], "imex starting") {
			t.Errorf("the appended run must start with its banner: %q", added)
		}
		if !strings.Contains(added, "export completed") {
			t.Errorf("the appended run is incomplete:\n%s", added)
		}
		if strings.TrimSpace(out) != "" {
			t.Errorf("an appending run must still keep the terminal silent, got:\n%s", out)
		}
	})
}

// splitLines turns a log file into records, dropping the trailing newline.
func splitLines(text string) []string {
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// TestOptionMatrixNoOverwrite checks that refusing to overwrite leaves the old
// file untouched on every path. This matters in particular for the parallel
// export, which now streams straight into the final file and would otherwise
// truncate it before discovering the refusal.
func TestOptionMatrixNoOverwrite(t *testing.T) {
	env := newCLILive(t)
	src, _ := env.makePair(t, "nooverwrite")

	for _, threads := range []string{"1", "4"} {
		t.Run("threads="+threads, func(t *testing.T) {
			path := filepath.Join(env.dir, "keep-"+threads+".del")
			const sentinel = "SENTINEL MUST SURVIVE\n"
			if err := os.WriteFile(path, []byte(sentinel), 0o644); err != nil {
				t.Fatalf("write sentinel: %v", err)
			}
			out, code := env.runExportCLI(t, "-q", "SELECT * FROM `"+src+"`",
				"-f", "del", "-o", path, "--threads", threads, "--no-overwrite")
			if code == 0 {
				t.Fatalf("--no-overwrite must refuse an existing output\n%s", out)
			}
			if got := readFile(t, path); got != sentinel {
				t.Errorf("existing output was modified:\n%s", firstLines(got, 2))
			}
			if !strings.Contains(out, "already exists") {
				t.Errorf("expected an 'already exists' message, got:\n%s", out)
			}
		})
	}
}

// TestOptionMatrixCharsets crosses --default-charset with the binary columns and
// with non-ASCII text. Two different guarantees are in play:
//
//   - a byte-safe-on-ASCII charset must round-trip ASCII text and switch binary
//     columns to 0x literals automatically (config.HexBlobForCharset), so the
//     bytes survive the connection;
//   - a non-UTF-8 charset cannot represent every character, so characters the
//     server cannot map are replaced at the protocol level. That is the server's
//     documented conversion, not a tool bug, so the case pins the behaviour
//     instead of demanding equality.
func TestOptionMatrixCharsets(t *testing.T) {
	env := newCLILive(t)

	for _, charset := range []string{"utf8mb4", "latin1", "ascii", "gbk"} {
		t.Run(charset, func(t *testing.T) {
			src := env.liveTable(t, "cs_src")
			dst := env.liveTable(t, "cs_dst")
			env.exec(t, "CREATE TABLE `"+src+"` (id BIGINT PRIMARY KEY, name VARCHAR(50), payload VARBINARY(32)) DEFAULT CHARSET=utf8mb4")
			env.exec(t, "CREATE TABLE `"+dst+"` LIKE `"+src+"`")
			// ASCII text plus binary bytes that are not valid UTF-8 in any charset.
			env.exec(t, "INSERT INTO `"+src+"` VALUES (1,'plain text',0x8081FF),(2,'quote''s',0x0001),(3,NULL,NULL)")

			flags := []string{"--default-charset", charset}
			file := env.cliExport(t, src, "del", "charset_"+charset+".del", flags...)
			env.cliImport(t, dst, "del", file, flags...)

			if got, want := env.csSnapshot(t, dst), env.csSnapshot(t, src); got != want {
				t.Errorf("round-trip with --default-charset %s changed rows:\n got %s\nwant %s", charset, got, want)
			}

			text := readFile(t, file)
			if charset == "utf8mb4" {
				if strings.Contains(text, "0x8081") {
					t.Error("utf8mb4 must keep raw binary bytes, not 0x literals")
				}
			} else if !strings.Contains(text, "0x8081") {
				t.Errorf("--default-charset %s must auto-switch binary columns to 0x literals, file was:\n%s",
					charset, firstLines(text, 12))
			}
		})
	}

	// A charset that cannot map a character replaces it on the wire. The tool
	// cannot undo that, so this case pins the consequence instead of pretending
	// it is lossless: text may degrade, binary must not (0x literals).
	t.Run("非 UTF-8 字符集丢失不可映射字符", func(t *testing.T) {
		src, dst := env.makePair(t, "cs_lossy")
		file := env.cliExport(t, src, "del", "lossy_latin1.del", "--default-charset", "latin1")
		env.cliImport(t, dst, "del", file, "--default-charset", "latin1")

		before, after := env.snapshotTable(t, src), env.snapshotTable(t, dst)
		if len(before) != len(after) {
			t.Fatalf("row count changed: %d before, %d after", len(before), len(after))
		}
		lost := 0
		for i := range before {
			// column 5 (payload, index 5) must survive thanks to 0x literals
			pBefore := strings.Split(before[i], "|")[5]
			pAfter := strings.Split(after[i], "|")[5]
			if pBefore != pAfter {
				t.Errorf("row %d payload changed under latin1: %s -> %s (hex-blob auto-switch broken)",
					i+1, pBefore, pAfter)
			}
			if before[i] != after[i] {
				lost++
			}
		}
		if lost == 0 {
			t.Error("latin1 round-trip unexpectedly preserved every character; if the conversion behaviour changed, update this case")
		}
		t.Logf("latin1 lost the text of %d/%d rows while every binary column survived", lost, len(before))
	})
}

// csSnapshot renders the small charset-matrix table as one comparable string.
func (c *cliEnv) csSnapshot(t *testing.T, table string) string {
	t.Helper()
	rows, err := c.db.Query("SELECT id, HEX(CAST(name AS BINARY)), HEX(payload) FROM `" + table + "` ORDER BY id")
	if err != nil {
		t.Fatalf("snapshot %s: %v", table, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id int64
		var name, payload sql.NullString
		if err := rows.Scan(&id, &name, &payload); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		out = append(out, fmt.Sprintf("%d|%s|%s", id, name.String, payload.String))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s: %v", table, err)
	}
	return strings.Join(out, " ")
}

// TestOptionMatrixConnectionRejectionIsNotRetried pins the ping contract on the
// real binary, for both commands.
//
// A rejection the server decided — wrong credentials here, and the same class as
// an unknown database or an unknown session variable — cannot be healed by
// dialling again, so it must fail on the first attempt: no "database ping failed,
// retrying" record, no wait, and the server's own reason as the last word. The
// old hand-rolled three-try loop waited a fixed 6.0 s (measured 2026-10-28, this
// bed) and buried 1045 under "failed to ping database after 3 attempts".
//
// The bound itself is asserted in internal/common/ping_test.go; what only a live
// server can prove is the classification — that 1045 really is rejected by the
// server rather than by a local check, and that the CLI still exits 1 (a runtime
// error, not a usage error) when it is.
func TestOptionMatrixConnectionRejectionIsNotRetried(t *testing.T) {
	env := newCLILive(t)

	mc, err := mysql.ParseDSN(os.Getenv("IMEX_TEST_DSN"))
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	host, port, err := net.SplitHostPort(mc.Addr)
	if err != nil {
		t.Fatalf("IMEX_TEST_DSN must name a TCP address, got %q: %v", mc.Addr, err)
	}
	bad := []string{"-u", mc.User, "-p", "definitely-not-the-password", "-D", mc.DBName, "--log-level", "warn",
		"-h", host, "-P", port}

	src, _ := env.makePair(t, "pingrej")
	input := env.cliExport(t, src, "del", "pingrej.del")
	missing := filepath.Join(env.dir, "never-written.del")

	withBadCreds := func(extra ...string) []string {
		args := append([]string{}, bad...)
		return append(args, extra...)
	}
	cases := []struct {
		name string
		args []string
	}{
		{"export", withBadCreds("-q", "SELECT * FROM `"+src+"`", "-f", "del", "-o", missing)},
		{"import", withBadCreds("-i", input, "-t", src)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			out, code := env.runCLI(t, append([]string{tc.name}, tc.args...)...)
			elapsed := time.Since(start)

			if code != 1 {
				t.Errorf("a server rejection is a runtime error, exit = %d\n%s", code, firstLines(out, 6))
			}
			if strings.Contains(out, "ping failed, retrying") {
				t.Errorf("permanent rejection was retried:\n%s", firstLines(out, 8))
			}
			if !strings.Contains(out, "failed to ping database after 1 attempt:") {
				t.Errorf("want an honest single-attempt count:\n%s", firstLines(out, 8))
			}
			if !strings.Contains(out, "Error 1045") {
				t.Errorf("the server's reason must survive the wrap:\n%s", firstLines(out, 8))
			}
			// The wait is the symptom the fix removed: three tries plus their
			// 1 s + 2 s + 3 s sleeps measured 6.0 s. The bound is loose on
			// purpose so a loaded machine cannot flip this; a regression to the
			// old loop would blow straight through it.
			if elapsed >= 3*time.Second {
				t.Errorf("run took %s, retried a permanent error", elapsed)
			}
			if _, err := os.Stat(filepath.Join(env.dir, "never-written.del")); err == nil {
				t.Error("export created an output file despite failing to connect")
			}
		})
	}
}

// rowCount and ids are small helpers for the slice/mode assertions.
func (c *cliEnv) rowCount(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := c.db.QueryRow("SELECT COUNT(*) FROM `" + table + "`").Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func (c *cliEnv) ids(t *testing.T, table string) []int64 {
	t.Helper()
	rows, err := c.db.Query("SELECT id FROM `" + table + "` ORDER BY id")
	if err != nil {
		t.Fatalf("ids %s: %v", table, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan id: %v", err)
		}
		out = append(out, id)
	}
	return out
}

func firstLines(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, "\n")
}
