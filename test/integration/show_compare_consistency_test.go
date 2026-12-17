package integration

// Live consistency tests for `show` vs `compare`.
//
// The definition-comparison subcommands (`compare vws/trg/evt/prc/fcn/sch`)
// read each side's DDL through the exact same path `show <kind>` uses:
// show.Run with --sql-dialect auto. That shared path is the whole point — a
// `show`-visible definition must be what `compare` compares. These tests pin
// that contract end to end against a real server:
//
//   1. Same source   — for every definition kind, the number of normalised
//      lines in `show <kind>` equals the "same" line count `compare <kind>`
//      reports for a self-comparison, and the report says "Definitions match".
//   2. Real diff     — for two genuinely different views, a CompareDefinition
//      computed here from the two `show` outputs yields the same same/diff
//      counts the compare CLI reports from its own database reads; and
//      --fail-on-diff exits 3.
//   3. Kind parity   — show's kind set and compare's comparison set agree:
//      table is compared structurally, every other kind is compared as a
//      definition. No kind is visible in one and missing from the other.
//
// Skipped unless IMEX_TEST_DSN is set (same gate as every other live case).

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/imex/internal/compare"
	"github.com/imex/internal/show"
)

// compareSummary is the exact tail line RenderDefinition writes:
//
//	Summary: N same, M differing lines.  Definitions match (normalised).
//	Summary: N same, M differing lines.  Definitions differ.
var compareSummaryRE = regexp.MustCompile(`Summary: (\d+) same, (\d+) differing lines\.\s*(Definitions match|Definitions differ)`)

type parsedSummary struct {
	same, diff int
	match      bool
}

func parseSummary(t *testing.T, report string) parsedSummary {
	t.Helper()
	m := compareSummaryRE.FindStringSubmatch(report)
	if m == nil {
		t.Fatalf("no Summary line in compare report:\n%s", report)
	}
	var s parsedSummary
	if _, err := fmt.Sscanf(m[1], "%d", &s.same); err != nil {
		t.Fatalf("parse same count %q: %v", m[1], err)
	}
	if _, err := fmt.Sscanf(m[2], "%d", &s.diff); err != nil {
		t.Fatalf("parse diff count %q: %v", m[2], err)
	}
	s.match = m[3] == "Definitions match"
	return s
}

// cmpConn holds the connection facts needed to build the symmetric --to-*
// right side of a compare invocation from the same DSN the left side uses.
type cmpConn struct {
	host, port, user, pass, db string
}

func liveCmpConn(t *testing.T) cmpConn {
	t.Helper()
	dsn := os.Getenv("IMEX_TEST_DSN")
	if dsn == "" {
		t.Skip("set IMEX_TEST_DSN to run live show/compare consistency tests")
	}
	mc, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse IMEX_TEST_DSN: %v", err)
	}
	if mc.Net != "tcp" {
		t.Fatalf("IMEX_TEST_DSN must name a TCP address, got %q", mc.Net)
	}
	host, port, err := net.SplitHostPort(mc.Addr)
	if err != nil {
		t.Fatalf("split DSN address %q: %v", mc.Addr, err)
	}
	return cmpConn{host: host, port: port, user: mc.User, pass: mc.Passwd, db: mc.DBName}
}

// connArgs returns the shared left-side connection flags used by both show and
// compare. They are spelled out here rather than reused from cliEnv.base, which
// deliberately omits -E and expects IMEX_ENGINE from the environment; a
// self-contained test must not depend on that ambient setting.
func (c cmpConn) connArgs(db string) []string {
	return []string{
		"-E", "mysql", "-h", c.host, "-P", c.port,
		"-u", c.user, "-p", c.pass, "-D", db, "--log-level", "error",
	}
}

// showDefArgs builds the full argv for one `show <kind> <obj>` invocation.
func (c cmpConn) showDefArgs(kind, obj, db string) []string {
	args := []string{"show", kind, obj}
	return append(args, c.connArgs(db)...)
}

// compareDefArgs builds the full argv for one `compare <kind>` invocation,
// with both sides pointed at the live server (defaulting to the same database).
func (c cmpConn) compareDefArgs(kind, leftDB, leftObj, rightDB, rightObj string, extra ...string) []string {
	args := []string{"compare", kind}
	args = append(args, c.connArgs(leftDB)...)
	args = append(args, "-t", leftObj,
		"--to-engine", "mysql", "--to-host", c.host, "--to-port", c.port,
		"--to-user", c.user, "--to-password", c.pass,
		"--to-database", rightDB, "--to-table", rightObj)
	return append(args, extra...)
}

// showDefConsistencyFixtures creates the objects the definition tests compare.
// Two views differ only in their WHERE clause so a real, bounded diff exists.
type showDefConsistencyFixtures struct {
	db                       string
	viewA, viewB             string
	trigger, event, proc, fn string
}

func newShowDefConsistencyFixtures(t *testing.T, env *cliEnv) *showDefConsistencyFixtures {
	t.Helper()
	c := liveCmpConn(t)
	base := fmt.Sprintf("imex_it_sdc_%d", time.Now().UnixNano())
	f := &showDefConsistencyFixtures{
		db:      c.db,
		viewA:   base + "_va",
		viewB:   base + "_vb",
		trigger: base + "_trg",
		event:   base + "_evt",
		proc:    base + "_prc",
		fn:      base + "_fn",
	}

	tbl := base + "_t"
	env.exec(t, fmt.Sprintf("CREATE TABLE `%s` (`id` INT NOT NULL PRIMARY KEY, `name` VARCHAR(20) NULL, KEY `idx_%s` (`name`)) ENGINE=InnoDB", tbl, base))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP TABLE IF EXISTS `" + tbl + "`") })

	env.exec(t, fmt.Sprintf("CREATE VIEW `%s` AS SELECT `id`, `name` FROM `%s` WHERE `id` > 0", f.viewA, tbl))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP VIEW IF EXISTS `" + f.viewA + "`") })
	env.exec(t, fmt.Sprintf("CREATE VIEW `%s` AS SELECT `id`, `name` FROM `%s` WHERE `id` > 100", f.viewB, tbl))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP VIEW IF EXISTS `" + f.viewB + "`") })

	env.exec(t, fmt.Sprintf("CREATE TRIGGER `%s` BEFORE INSERT ON `%s` FOR EACH ROW SET @imex_sdc = 1", f.trigger, tbl))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP TRIGGER IF EXISTS `" + f.trigger + "`") })
	env.exec(t, fmt.Sprintf("CREATE EVENT `%s` ON SCHEDULE EVERY 1 DAY DISABLE DO SELECT 1", f.event))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP EVENT IF EXISTS `" + f.event + "`") })
	env.exec(t, fmt.Sprintf("CREATE PROCEDURE `%s`(IN `a` INT) BEGIN SELECT `a`; END", f.proc))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP PROCEDURE IF EXISTS `" + f.proc + "`") })
	env.exec(t, fmt.Sprintf("CREATE FUNCTION `%s`(p INT) RETURNS INT DETERMINISTIC BEGIN RETURN p + 1; END", f.fn))
	t.Cleanup(func() { _, _ = env.db.Exec("DROP FUNCTION IF EXISTS `" + f.fn + "`") })
	return f
}

// TestLive_ShowCompareSameSource pins contract 1: for each definition kind,
// `show` emits exactly the lines that `compare` normalises and self-matches.
// A show/compare path split would change either the line count or the verdict.
func TestLive_ShowCompareSameSource(t *testing.T) {
	env := newCLILive(t)
	c := liveCmpConn(t)
	f := newShowDefConsistencyFixtures(t, env)

	cases := []struct {
		kind string
		obj  string // object reference for both show and compare -t/--to-table
	}{
		{"sch", f.db},
		{"vws", f.viewA},
		{"trg", f.trigger},
		{"evt", f.event},
		{"prc", f.proc},
		{"fcn", f.fn},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			showOut, showErr, code := runIMEXSplit(t, c.showDefArgs(tc.kind, tc.obj, f.db))
			if code != 0 {
				t.Fatalf("show %s %s exit %d\nstderr:\n%s", tc.kind, tc.obj, code, showErr)
			}
			showLines := compare.NormaliseDefinitionLines(showOut)
			if len(showLines) == 0 {
				t.Fatalf("show %s %s printed no definition lines", tc.kind, tc.obj)
			}

			stdout, stderr, code := runIMEXSplit(t, c.compareDefArgs(tc.kind, f.db, tc.obj, f.db, tc.obj))
			if code != 0 {
				t.Fatalf("compare %s self exit %d\nstderr:\n%s", tc.kind, code, stderr)
			}
			sum := parseSummary(t, stdout)
			if !sum.match || sum.diff != 0 {
				t.Fatalf("compare %s self must match, got same=%d diff=%d match=%v\n%s",
					tc.kind, sum.same, sum.diff, sum.match, stdout)
			}
			if sum.same != len(showLines) {
				t.Errorf("show/compare source split: show %s produced %d normalised lines, but compare self-matched %d\nshow:\n%s\nreport:\n%s",
					tc.kind, len(showLines), sum.same, showOut, stdout)
			}
		})
	}
}

// TestLive_ShowCompareRealDiff pins contract 2: a CompareDefinition computed
// here from two `show` outputs must agree, count for count, with what the
// compare CLI derives from its own independent database reads. This is the
// strict statement that compare compares exactly what show displays.
func TestLive_ShowCompareRealDiff(t *testing.T) {
	env := newCLILive(t)
	c := liveCmpConn(t)
	f := newShowDefConsistencyFixtures(t, env)

	showA, showErrA, code := runIMEXSplit(t, c.showDefArgs("vws", f.viewA, f.db))
	if code != 0 {
		t.Fatalf("show view A exit %d\nstderr:\n%s", code, showErrA)
	}
	showB, showErrB, code := runIMEXSplit(t, c.showDefArgs("vws", f.viewB, f.db))
	if code != 0 {
		t.Fatalf("show view B exit %d\nstderr:\n%s", code, showErrB)
	}

	expected := compare.CompareDefinition("view",
		compare.DefinitionText{Lines: compare.NormaliseDefinitionLines(showA)},
		compare.DefinitionText{Lines: compare.NormaliseDefinitionLines(showB)})
	if expected.Same {
		t.Fatalf("the two fixtures were expected to differ, but their show output normalised identically")
	}

	stdout, stderr, code := runIMEXSplit(t, c.compareDefArgs("vws", f.db, f.viewA, f.db, f.viewB))
	if code != 0 {
		t.Fatalf("compare vws diff exit %d\nstderr:\n%s", code, stderr)
	}
	sum := parseSummary(t, stdout)
	if sum.match {
		t.Fatalf("compare vws must report a difference, got match\n%s", stdout)
	}
	if sum.same != expected.Counts.Same || sum.diff != expected.Counts.Diff {
		t.Errorf("show-derived verdict != compare CLI verdict: show gave %d same/%d diff, CLI gave %d same/%d diff\nreport:\n%s",
			expected.Counts.Same, expected.Counts.Diff, sum.same, sum.diff, stdout)
	}

	// --fail-on-diff turns the same normalised difference into exit 3.
	_, stderr, code = runIMEXSplit(t, c.compareDefArgs("vws", f.db, f.viewA, f.db, f.viewB, "--fail-on-diff"))
	if code != 3 {
		t.Fatalf("compare vws --fail-on-diff exit = %d, want 3\nstderr:\n%s", code, stderr)
	}
}

// TestLive_ShowCompareKindParity pins contract 3: every kind show can display
// has a compare counterpart (table compared structurally, the rest as
// definitions), and none is missing from either command's help surface.
func TestLive_ShowCompareKindParity(t *testing.T) {
	if os.Getenv("IMEX_TEST_DSN") == "" {
		t.Skip("TestMain builds the CLI binary only for the live suite")
	}

	showHelp, err := exec.Command(cliBinary, "show", "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("show --help: %v\n%s", err, showHelp)
	}
	compareHelp, err := exec.Command(cliBinary, "compare", "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("compare --help: %v\n%s", err, compareHelp)
	}

	// show.ShortNames() is the registration source of truth for both trees;
	// compare owns all of them, table via a typed subcommand and the others via
	// newCompareDefinitionCmd. Assert each short name is reachable in both helps.
	for _, k := range show.Kinds() {
		if !helpListsCommand(string(showHelp), k.Short) {
			t.Errorf("show --help does not list kind %q", k.Short)
		}
		want := k.Short
		if k.Full == "table" {
			// table is compared structurally; its canonical subcommand name is
			// "table" (tab is an alias), so check the full name here.
			want = k.Full
		}
		if !helpListsCommand(string(compareHelp), want) {
			t.Errorf("compare --help does not list counterpart %q for show kind %q", want, k.Short)
		}
	}
}

// helpListsCommand reports whether a cobra help block lists a subcommand name
// at the start of a line (indented as cobra renders "  name  description").
func helpListsCommand(help, name string) bool {
	for _, line := range strings.Split(help, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, name+" ") || trimmed == name {
			return true
		}
	}
	return false
}
