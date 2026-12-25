package backend

import (
	"errors"
	"strings"
	"testing"
)

// TestRefusalTablesAreInReportingOrder pins the shape of each engine's tables:
// which command has rules, how many, in what order, and under what label.
//
// The order is the message a doubly-invalid run gets, so it is contract face ③ and
// lives with the dialect that owns the rules. cmd/engine_test.go asserts the whole
// sentences against the CLI; this pins the parts that must not be re-sorted, renamed
// or quietly dropped when a rule moves between files.
func TestRefusalTablesAreInReportingOrder(t *testing.T) {
	cases := []struct {
		c    Command
		want []string // option labels, in order
	}{
		{CmdExport, []string{"--blob-encoding raw"}},
		{CmdImport, nil},
		{CmdList, []string{"list events", "list outlines"}},
		{CmdShow, []string{"show table", "show table"}},
	}
	for _, tc := range cases {
		rules := Must(EnginePG).Refusals(tc.c)
		if len(rules) != len(tc.want) {
			t.Fatalf("%s on pg has %d rules, want %d", engineScopeName(tc.c), len(rules), len(tc.want))
		}
		for i, r := range rules {
			if got := r.Option(RunOptions{ShowKind: "table"}); got != tc.want[i] {
				t.Errorf("rule %d of %s = %q, want %q", i, engineScopeName(tc.c), got, tc.want[i])
			}
			if !strings.Contains(r.Reason, ",") && len(r.Reason) < 40 {
				t.Errorf("rule %d of %s does not explain and offer an alternative: %q", i, engineScopeName(tc.c), r.Reason)
			}
		}
	}
	// MySQL refuses nothing on any command, which is what makes the cmd-side loop
	// engine-blind rather than pg-blind.
	for _, c := range []Command{CmdExport, CmdImport, CmdList, CmdShow} {
		if rules := Must(EngineMySQL).Refusals(c); len(rules) != 0 {
			t.Errorf("MySQL %s must refuse nothing, got %d rules", engineScopeName(c), len(rules))
		}
	}
	// An unknown command scope has no rules, so a new command cannot inherit one by
	// accident.
	if rules := Must(EnginePG).Refusals(Command(99)); len(rules) != 0 {
		t.Errorf("unknown scope must yield no rules, got %d", len(rules))
	}
}

func engineScopeName(c Command) string {
	switch c {
	case CmdExport:
		return "export"
	case CmdImport:
		return "import"
	case CmdList:
		return "list"
	case CmdShow:
		return "show"
	}
	return "unknown"
}

// TestRefusalPredicatesFireOnValueNotDefault pins which input trips which rule, and
// equally that a run's shipped defaults trip nothing: every remaining pg rule
// fires on a value, so a run that leaves the options at their shipped defaults is
// never refused. --session-var is no longer a refusal on pg at all — the engine
// honours it the way MySQL does — so it is not in the table.
func TestRefusalPredicatesFireOnValueNotDefault(t *testing.T) {
	byLabel := map[string][]func(RunOptions) bool{}
	for _, c := range []Command{CmdExport, CmdImport, CmdList, CmdShow} {
		for _, r := range Must(EnginePG).Refusals(c) {
			byLabel[r.Option(RunOptions{ShowKind: "table"})] = append(byLabel[r.Option(RunOptions{ShowKind: "table"})], r.Applies)
		}
	}
	cases := []struct {
		option string
		o      RunOptions
		want   bool
	}{
		{"--blob-encoding raw", RunOptions{NoHexBlob: true}, true},
		{"--blob-encoding raw", RunOptions{NoHexBlob: false}, false},
		{"list events", RunOptions{Object: "events"}, true},
		{"list events", RunOptions{Object: "tables"}, false},
		{"list outlines", RunOptions{Object: "outlines"}, true},
		{"list outlines", RunOptions{Object: "tables"}, false},
		// On pg the show kinds still refused are event and outline; the predicates
		// must fire on those values, not on any kind being set (view is supported).
		{"show table", RunOptions{ShowKind: "event"}, true},
		{"show table", RunOptions{ShowKind: "otl"}, true},
		{"show table", RunOptions{ShowKind: "view"}, false},
		{"show table", RunOptions{}, false},
	}
	for _, tc := range cases {
		preds, ok := byLabel[tc.option]
		if !ok {
			t.Fatalf("no pg rule labelled %q", tc.option)
		}
		got := false
		for _, applies := range preds {
			if applies(tc.o) {
				got = true
			}
		}
		if got != tc.want {
			t.Errorf("%q on %+v = %v, want %v", tc.option, tc.o, got, tc.want)
		}
	}
	// A run that names no option at all trips nothing on any label, in either
	// direction: the tables decide, and they are consulted before anything else.
	for label, preds := range byLabel {
		for _, applies := range preds {
			if applies(RunOptions{}) {
				t.Errorf("%q fires on an unset run", label)
			}
		}
	}
}

// TestValidateCharsetPinsBothMessages pins the pg rejection sentence byte for byte
// and the split between the two dialect methods: MySQL accepts every spelling
// (SET NAMES lets the server name it) but KnownCharset carries the 16-name list
// cmd's gate asks about; pg resolves the option to a client_encoding up front.
func TestValidateCharsetPinsBothMessages(t *testing.T) {
	wantPG := `invalid --default-charset "nonsense" with --engine pg: PostgreSQL has no such client encoding (supported: utf8mb4, latin1, gbk, gb18030, ascii)`
	if err := Must(EnginePG).ValidateCharset("nonsense"); err == nil || err.Error() != wantPG {
		t.Fatalf("pg charset rejection = %v, want %q", err, wantPG)
	}
	for _, charset := range []string{"utf8mb4", "UTF8MB4", " utf8 ", "latin1", "iso-8859-1", "gbk", "gb18030", "ascii", "us-ascii", "819", "936", "5488", "384", "utf8mb3", "utf-8", "1386", "1392"} {
		if err := Must(EnginePG).ValidateCharset(charset); err != nil {
			t.Errorf("pg must accept %q, got %v", charset, err)
		}
		if !Must(EnginePG).KnownCharset(charset) || !Must(EngineMySQL).KnownCharset(charset) {
			t.Errorf("both engines must know %q", charset)
		}
	}
	for _, charset := range []string{"nonsense", "", "gb2312"} {
		if err := Must(EngineMySQL).ValidateCharset(charset); err != nil {
			t.Errorf("MySQL ValidateCharset(%q) = %v, want nil", charset, err)
		}
		if Must(EngineMySQL).KnownCharset(charset) {
			t.Errorf("MySQL KnownCharset(%q) = true, want false", charset)
		}
	}
}

// TestEngineNameInRefusalMessageIsTheValue is the reason cmd formats the sentence
// with the engine rather than hard-coding "pg": a third dialect's rules must read as
// that dialect's name, and the label text here is what a run prints.
func TestEngineNameInRefusalMessageIsTheValue(t *testing.T) {
	rules := Must(EnginePG).Refusals(CmdList)
	if len(rules) != 2 {
		t.Fatalf("want two list rules, got %d", len(rules))
	}
	msg := rules[0].Option(RunOptions{Object: "events"}) + " is not supported with --engine " + string(EnginePG)
	if msg != "list events is not supported with --engine pg" {
		t.Errorf("refusal prefix = %q", msg)
	}
}

// TestDamengExportSQLIsNoLongerRefusedButImportStillIs pins the asymmetry the Dameng
// --format sql feature introduced: the writer gained a Dameng grammar so export no
// longer carries a --format sql rule, while the reader is still MySQL-grammar-only so
// import keeps refusing it. These tables are contract face ③ (the sentence a run
// prints), so a future edit that drops the import rule or re-adds an export rule must
// fail here rather than change what operators see unnoticed. cmd/engine_test.go
// asserts the whole sentences against the CLI; this pins the shape that owns them.
// Dameng now round-trips `--format sql` both ways: neither export nor import
// carries a --format sql rule. The SQL reader gained a dialect-aware path (it
// decodes HEXTORAW('..') binary and treats a backslash in an Oracle string as a
// literal byte), so a Dameng dump imports back into Dameng. These tables are
// contract face ③ (the sentence a run prints), so a future edit that re-adds a
// --format sql rule on either side must fail here rather than silently change what
// operators see. cmd/engine_test.go asserts the whole sentences against the CLI;
// this pins the shape that owns them.
func TestDamengSQLRoundTripsBothWays(t *testing.T) {
	exp := Must(EngineDM).Refusals(CmdExport)
	wantExp := []string{"--blob-encoding raw"}
	if len(exp) != len(wantExp) {
		t.Fatalf("dm export has %d rules, want %d", len(exp), len(wantExp))
	}
	for i, r := range exp {
		if got := r.Option(RunOptions{}); got != wantExp[i] {
			t.Errorf("dm export rule %d = %q, want %q", i, got, wantExp[i])
		}
	}
	for _, r := range exp {
		if r.Option(RunOptions{Format: "sql"}) == "--format sql" {
			t.Errorf("dm export must not refuse --format sql")
		}
		// --threads > 1 stopped being a refusal when the shard planner learned the
		// Dameng catalogue; re-adding it here would be a contract change, so it has
		// to fail this test rather than slip through as a deleted row.
		if r.Option(RunOptions{Threads: 4}) == "--threads" {
			t.Errorf("dm export must not refuse --threads > 1")
		}
	}
	imp := Must(EngineDM).Refusals(CmdImport)
	for _, r := range imp {
		if r.Option(RunOptions{Format: "sql"}) == "--format sql" {
			t.Errorf("dm import must no longer refuse --format sql; the reader is now Dameng-dialect aware")
		}
	}
	wantImp := []string{"--mode insert_update"}
	if len(imp) != len(wantImp) {
		t.Fatalf("dm import has %d rules, want %d", len(imp), len(wantImp))
	}
	for i, r := range imp {
		if got := r.Option(RunOptions{Mode: wantImp[i]}); got != wantImp[i] {
			t.Errorf("dm import rule %d = %q, want %q", i, got, wantImp[i])
		}
	}
	// --session-var left both tables when DM8 gained its ALTER SESSION SET
	// translation. Re-adding it as a refusal is a contract change and must
	// fail here rather than slip through as a deleted test row.
	for _, r := range append(append([]Refusal{}, exp...), imp...) {
		if r.Option(RunOptions{SessionVar: true}) == "--session-var" {
			t.Errorf("dm must no longer refuse --session-var")
		}
		if r.Applies(RunOptions{SessionVar: true}) {
			t.Errorf("a dm refusal must not fire merely because --session-var was named")
		}
	}
}

// TestOutlineRefusalsAcrossEngines pins the engine boundary for outline listing
// and printing: OceanBase reaches it through --engine mysql (with a VERSION()
// probe), GaussDB(DWS) through --engine gauss, and every other engine refuses
// with an explicit alternative.
func TestOutlineRefusalsAcrossEngines(t *testing.T) {
	for _, kind := range []string{"otl", "outline"} {
		if err := checkRefusal(Must(EngineGauss), CmdShow, RunOptions{ShowKind: kind}); err != nil {
			t.Errorf("gauss show %s must be allowed: %v", kind, err)
		}
	}
	if err := checkRefusal(Must(EngineGauss), CmdList, RunOptions{Object: "outlines"}); err != nil {
		t.Errorf("gauss list outlines must be allowed: %v", err)
	}
	for _, e := range []Engine{EnginePG, EngineDM, EngineMSSQL} {
		if err := checkRefusal(Must(e), CmdList, RunOptions{Object: "outlines"}); err == nil {
			t.Errorf("%s list outlines must be refused", e)
		}
		for _, kind := range []string{"otl", "outline"} {
			if err := checkRefusal(Must(e), CmdShow, RunOptions{ShowKind: kind}); err == nil {
				t.Errorf("%s show %s must be refused", e, kind)
			}
		}
	}
	for _, c := range []Command{CmdExport, CmdImport, CmdList, CmdShow} {
		if rules := Must(EngineMySQL).Refusals(c); len(rules) != 0 {
			t.Errorf("MySQL %s must keep zero static refusals (OceanBase is probed at runtime)", engineScopeName(c))
		}
	}
}

func checkRefusal(b Backend, c Command, o RunOptions) error {
	for _, r := range b.Refusals(c) {
		if r.Applies(o) {
			return errors.New(r.Reason)
		}
	}
	return nil
}
