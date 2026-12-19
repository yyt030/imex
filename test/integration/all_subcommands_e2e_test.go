package integration

// End-to-end tests for every leaf subcommand that the older per-command suites
// do not already drive through the compiled binary: version, encrypt, exec,
// profile, catalog snapshot, compare catalog/profile/variables and the four
// sqlfuzz commands (gen/run/cmp/sample). The export/import/list/show and the
// table/data/definition compare families already have their own live suites.
//
// Each case builds a fresh fixture and invokes cliBinary with real argv, so
// flag parsing, validation, connection wiring, the DB round-trip and the output
// contract are all on the path. Skipped unless IMEX_TEST_DSN is set, exactly
// like the rest of this package (TestMain builds the binary once).

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// e2eConn returns the shared MySQL connection flags plus the required engine
// selector, for the commands that connect to a single database.
func (c *cliEnv) e2eConn() []string {
	return append([]string{"-E", "mysql"}, c.base...)
}

// e2eToConn builds the --to-* flags for compare variables' right-hand side
// from the same DSN, so a self-vs-self comparison is guaranteed to match.
func (c *cliEnv) e2eToConn(t *testing.T) []string {
	t.Helper()
	mc, err := mysql.ParseDSN(os.Getenv("IMEX_TEST_DSN"))
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	host, port, err := net.SplitHostPort(mc.Addr)
	if err != nil {
		t.Fatalf("split DSN address %q: %v", mc.Addr, err)
	}
	return []string{
		"--to-engine", "mysql", "--to-host", host, "--to-port", port,
		"--to-user", mc.User, "--to-password", mc.Passwd,
	}
}

// e2eTable creates an isolated fixture table with three rows and registers its
// removal, so parallel or repeated runs never collide.
func (c *cliEnv) e2eTable(t *testing.T, prefix string) string {
	t.Helper()
	table := c.liveTable(t, prefix)
	c.exec(t, "CREATE TABLE `"+table+"` (id INT PRIMARY KEY, name VARCHAR(64), age INT)")
	c.exec(t, "INSERT INTO `"+table+"` VALUES (1,'alice',30),(2,'bob',25),(3,'carol',41)")
	return table
}

// mustExit0 fails with both streams when a command that should succeed does not.
func mustExit0(t *testing.T, args []string, stdout, stderr string, code int) {
	t.Helper()
	if code != 0 {
		t.Fatalf("imex %v exited %d\nstdout: %s\nstderr: %s", args, code, stdout, stderr)
	}
}

// requireE2EBinary skips offline runs: TestMain builds cliBinary only when a
// DSN is set. The DB-backed cases go through newCLILive (which skips for the
// same reason); version/encrypt need this explicit gate since they dial nothing.
func requireE2EBinary(t *testing.T) {
	t.Helper()
	if cliBinary == "" {
		t.Skip("set IMEX_TEST_DSN so TestMain builds the CLI binary")
	}
}

func TestE2EVersion(t *testing.T) {
	requireE2EBinary(t)
	stdout, stderr, code := runIMEXSplit(t, []string{"version"})
	mustExit0(t, []string{"version"}, stdout, stderr, code)
	for _, want := range []string{"imex version", "Git commit:", "Build time:", "Go version:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("version output missing %q:\n%s", want, stdout)
		}
	}
}

func TestE2EEncrypt(t *testing.T) {
	requireE2EBinary(t)
	t.Setenv("IMEX_KEY", "e2e-fixed-key-123")
	stdout, stderr, code := runIMEXSplit(t, []string{"encrypt", "s3cr3t-password"})
	mustExit0(t, []string{"encrypt", "..."}, stdout, stderr, code)
	enc := strings.TrimSpace(stdout)
	if !strings.HasPrefix(enc, "ENC:") {
		t.Errorf("encrypt output = %q, want ENC: prefix", enc)
	}
	if strings.Contains(enc, "s3cr3t-password") {
		t.Error("encrypt leaked the plaintext password")
	}
	// A different run with the same key must not reproduce the same ciphertext
	// (AES-GCM uses a random nonce).
	stdout2, _, code2 := runIMEXSplit(t, []string{"encrypt", "s3cr3t-password"})
	mustExit0(t, []string{"encrypt", "..."}, stdout2, "", code2)
	if strings.TrimSpace(stdout2) == enc {
		t.Error("encrypt produced identical ciphertext twice (nonce reused)")
	}
}

func TestE2EExec(t *testing.T) {
	env := newCLILive(t)
	table := env.e2eTable(t, "exec")

	args := append([]string{"exec"}, append(env.e2eConn(),
		"SELECT id, name FROM `"+table+"` ORDER BY id")...)
	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	for _, want := range []string{"id", "name", "alice", "bob", "carol"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("exec output missing %q:\n%s", want, stdout)
		}
	}

	// A write statement reports affected rows and really changes the table.
	args = append([]string{"exec"}, append(env.e2eConn(),
		"INSERT INTO `"+table+"` VALUES (4,'dave',55)")...)
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	var n int
	if err := env.db.QueryRow("SELECT COUNT(*) FROM `" + table + "`").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Errorf("row count after exec INSERT = %d, want 4", n)
	}
}

func TestE2EProfileAndCompareProfile(t *testing.T) {
	env := newCLILive(t)
	table := env.e2eTable(t, "prof")
	dir := t.TempDir()
	left := filepath.Join(dir, "before.prof.jsonl")
	right := filepath.Join(dir, "after.prof.jsonl")

	args := append([]string{"profile"}, append(env.e2eConn(),
		"-t", table, "-o", left)...)
	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	data, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), table) || !strings.Contains(string(data), `"rows":3`) {
		t.Errorf("profile content unexpected:\n%s", data)
	}

	// A second profile of the same table is byte-identical in its logical fields.
	args = append([]string{"profile"}, append(env.e2eConn(),
		"-t", table, "-o", right)...)
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)

	// Compare the two profiles: they match, so even --fail-on-diff exits 0.
	args = []string{"compare", "profile", left, right, "--fail-on-diff", "--show-same"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	if !strings.Contains(stdout, "Profiles match") {
		t.Errorf("compare profile did not report a match:\n%s", stdout)
	}
}

func TestE2ECatalogSnapshotAndCompareCatalog(t *testing.T) {
	env := newCLILive(t)
	table := env.e2eTable(t, "cat")
	view := table + "_v"
	env.exec(t, "CREATE VIEW `"+view+"` AS SELECT id, name FROM `"+table+"`")
	dir := t.TempDir()
	left := filepath.Join(dir, "before.snap.jsonl")
	right := filepath.Join(dir, "after.snap.jsonl")

	args := append([]string{"catalog", "snapshot"}, append(env.e2eConn(),
		"-o", left)...)
	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	data, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"type":"meta"`, table, view, `"kind":"table"`, `"kind":"view"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("snapshot content missing %q:\n%s", want, data)
		}
	}

	// Snapshot again with no schema change; the two are logically equal.
	args = append([]string{"catalog", "snapshot"}, append(env.e2eConn(),
		"-o", right)...)
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)

	args = []string{"compare", "catalog", left, right, "--fail-on-diff", "--show-same"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	if !strings.Contains(stdout, "Catalogs match") {
		t.Errorf("compare catalog did not report a match:\n%s", stdout)
	}
}

func TestE2ECompareVariables(t *testing.T) {
	env := newCLILive(t)
	args := append([]string{"compare", "variables"}, env.e2eConn()...)
	args = append(args, env.e2eToConn(t)...)
	args = append(args, "--fail-on-diff")

	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	if !strings.Contains(stdout, "Variables match") || !strings.Contains(stdout, "same") {
		t.Errorf("compare variables did not report a match:\n%s", stdout)
	}
}

// TestE2ESqlfuzzPipeline drives all four sqlfuzz commands as one chain:
// sample -> gen (offline) -> run -> cmp. This mirrors the documented workflow
// and proves each command consumes the previous one's real on-disk artifact.
func TestE2ESqlfuzzPipeline(t *testing.T) {
	env := newCLILive(t)
	table := env.e2eTable(t, "fuzz")
	dir := t.TempDir()
	mapper := filepath.Join(dir, "E2EMapper.xml")
	sample := filepath.Join(dir, "sample.json")
	sqlDir := filepath.Join(dir, "fuzzsql")
	leftReport := filepath.Join(dir, "left.jsonl")
	rightReport := filepath.Join(dir, "right.jsonl")

	mapperXML := fmt.Sprintf(`<mapper namespace="e2e">
  <select id="allRows">SELECT id, name, age FROM %s</select>
  <select id="byId">SELECT id, name FROM %s WHERE id = #{uid}</select>
</mapper>`, table, table)
	if err := os.WriteFile(mapper, []byte(mapperXML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. sample: connect once and persist a reusable JSON snapshot.
	args := append([]string{"sqlfuzz", "sample", "--sample-table", table}, env.e2eConn()...)
	args = append(args, "-o", sample)
	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	data, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Columns"`, `"ColumnNames"`, `"TypeFamily"`, `name`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("sample snapshot missing %q:\n%s", want, data)
		}
	}

	// 2. gen: replay the snapshot fully offline into executable SQL files.
	args = []string{"sqlfuzz", "generate", "--xml", mapper, "--sample-file", sample,
		"--out-dir", sqlDir, "--iterations-per-id", "3", "--seed", "42"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	manifest, err := os.ReadFile(filepath.Join(sqlDir, "manifest.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `"allRows"`) || !strings.Contains(string(manifest), `"byId"`) {
		t.Errorf("gen manifest missing ids:\n%s", manifest)
	}
	entries, err := os.ReadDir(sqlDir)
	if err != nil {
		t.Fatal(err)
	}
	sqlFiles := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			sqlFiles++
		}
	}
	if sqlFiles != 6 {
		t.Errorf("gen produced %d SQL files, want 6", sqlFiles)
	}

	// 3. run: execute the generated set twice against the same database.
	for _, report := range []string{leftReport, rightReport} {
		args = append([]string{"sqlfuzz", "run", "--sql-dir", sqlDir, "--report", report}, env.e2eConn()...)
		args = append(args, "--repeat", "2", "--warmup", "1")
		stdout, stderr, code = runIMEXSplit(t, args)
		mustExit0(t, args, stdout, stderr, code)
		rep, err := os.ReadFile(report)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(rep), `"status":"ok"`) {
			t.Errorf("run report has no ok case:\n%s", rep)
		}
	}

	// 4. cmp: the two identical runs must be all-same even under --fail-on-diff.
	args = []string{"sqlfuzz", "compare", "--left-report", leftReport,
		"--right-report", rightReport, "--show-same", "--fail-on-diff"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	if !strings.Contains(stdout, "0 差异") || !strings.Contains(stdout, "汇总：") {
		t.Errorf("cmp did not report zero differences:\n%s", stdout)
	}

	// Negative path: flip one result value on the right and require exit 3.
	rep, err := os.ReadFile(rightReport)
	if err != nil {
		t.Fatal(err)
	}
	flipped := strings.Replace(string(rep), `alice`, `ZZZ`, 1)
	if flipped == string(rep) {
		t.Fatal("fixture row 'alice' not found in report; cannot build a diff")
	}
	if err := os.WriteFile(rightReport, []byte(flipped), 0o644); err != nil {
		t.Fatal(err)
	}
	args = []string{"sqlfuzz", "compare", "--left-report", leftReport,
		"--right-report", rightReport, "--fail-on-diff"}
	stdout, stderr, code = runIMEXSplit(t, args)
	if code != 3 {
		t.Errorf("cmp --fail-on-diff on a changed report exited %d, want 3\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
}

// TestE2ESqlfuzzStratifiedSkew exercises the small-account/large-account case:
// head sampling would drown SMALL in BIG rows, while stratified sampling must
// put both account ids into the snapshot, the generated SQL and both reports,
// which cmp then proves are byte-stable across two runs.
func TestE2ESqlfuzzStratifiedSkew(t *testing.T) {
	env := newCLILive(t)
	table := env.liveTable(t, "fuzz_skew")
	env.exec(t, "CREATE TABLE `"+table+"` (id INT PRIMARY KEY, account_id VARCHAR(16), amount INT)")
	for i := 1; i <= 40; i++ {
		env.exec(t, fmt.Sprintf("INSERT INTO `%s` VALUES (%d,'BIG',%d)", table, i, i))
	}
	env.exec(t, fmt.Sprintf("INSERT INTO `%s` VALUES (1000,'SMALL',1)", table))

	dir := t.TempDir()
	mapper := filepath.Join(dir, "SkewMapper.xml")
	sample := filepath.Join(dir, "sample.json")
	sqlDir := filepath.Join(dir, "fuzzsql")
	leftReport := filepath.Join(dir, "left.jsonl")
	rightReport := filepath.Join(dir, "right.jsonl")
	mapperXML := fmt.Sprintf(`<mapper namespace="skew">
  <select id="byAccount">SELECT id, amount FROM %s WHERE account_id = #{account_id}</select>
</mapper>`, table)
	if err := os.WriteFile(mapper, []byte(mapperXML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. sample with stratification: BIG and SMALL must both enter the pools.
	args := append([]string{"sqlfuzz", "sample", "--sample-table", table,
		"--stratify-by", "account_id", "--stratify-groups", "4", "--sample-rows", "3"}, env.e2eConn()...)
	args = append(args, "-o", sample)
	stdout, stderr, code := runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	data, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"BIG"`, `"SMALL"`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("stratified sample missing %s:\n%s", want, data)
		}
	}

	// 2. gen offline: both account values must reach the generated SQL files.
	args = []string{"sqlfuzz", "generate", "--xml", mapper, "--sample-file", sample,
		"--out-dir", sqlDir, "--iterations-per-id", "12", "--dedup", "--seed", "42"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	entries, err := os.ReadDir(sqlDir)
	if err != nil {
		t.Fatal(err)
	}
	var generated strings.Builder
	sqlFiles := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		sqlFiles++
		b, err := os.ReadFile(filepath.Join(sqlDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		generated.Write(b)
	}
	if sqlFiles == 0 {
		t.Fatal("gen produced no SQL files")
	}
	for _, want := range []string{`'BIG'`, `'SMALL'`} {
		if !strings.Contains(generated.String(), want) {
			t.Fatalf("generated SQL missing %s:\n%s", want, generated.String())
		}
	}

	// 3. run twice and cmp: the skew fixture must still compare cleanly.
	for _, report := range []string{leftReport, rightReport} {
		args = append([]string{"sqlfuzz", "run", "--sql-dir", sqlDir, "--report", report}, env.e2eConn()...)
		args = append(args, "--repeat", "2", "--warmup", "1")
		stdout, stderr, code = runIMEXSplit(t, args)
		mustExit0(t, args, stdout, stderr, code)
	}
	args = []string{"sqlfuzz", "compare", "--left-report", leftReport, "--right-report", rightReport, "--fail-on-diff"}
	stdout, stderr, code = runIMEXSplit(t, args)
	mustExit0(t, args, stdout, stderr, code)
	if !strings.Contains(stdout, "0 差异") {
		t.Errorf("stratified skew cmp did not report zero differences:\n%s", stdout)
	}
}
