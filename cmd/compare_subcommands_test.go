package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
	"github.com/imex/internal/show"
)

// TestCompareSubcommandTree pins the command tree: the bare compare (and its
// cmp alias) keeps its identity, while table/tab resolve to the structure
// subcommand, the former object/obj names stay as compatibility aliases, and
// data resolves to the digest subcommand. This is the contract the split is
// built on.
func TestCompareSubcommandTree(t *testing.T) {
	cases := []struct {
		path []string
		want string
	}{
		{[]string{"compare"}, "compare"},
		{[]string{"cmp"}, "compare"},
		{[]string{"compare", "table"}, "table"},
		{[]string{"compare", "tab"}, "table"},
		{[]string{"compare", "object"}, "table"}, // compat alias
		{[]string{"compare", "obj"}, "table"},    // compat alias
		{[]string{"cmp", "table"}, "table"},
		{[]string{"cmp", "tab"}, "table"},
		{[]string{"cmp", "object"}, "table"}, // compat alias
		{[]string{"cmp", "obj"}, "table"},    // compat alias
		{[]string{"compare", "data"}, "data"},
		{[]string{"cmp", "data"}, "data"},
	}
	for _, c := range cases {
		leaf, _, err := rootCmd.Find(c.path)
		if err != nil {
			t.Errorf("Find(%v): %v", c.path, err)
			continue
		}
		if leaf.Name() != c.want {
			t.Errorf("Find(%v) = %q, want %q", c.path, leaf.Name(), c.want)
		}
	}
}

// TestCompareSubcommandAliases checks the structure subcommand's names: table
// is canonical, tab is the advertised short alias, and the former object/obj
// names are kept as compatibility aliases from v0.77.0. Data has no alias.
func TestCompareSubcommandAliases(t *testing.T) {
	tab := newCompareObjectCmd()
	if tab.Name() != "table" {
		t.Errorf("structure subcommand name = %q, want table", tab.Name())
	}
	for _, want := range []string{"tab", "obj", "object"} {
		found := false
		for _, a := range tab.Aliases {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("table aliases = %v, want %q", tab.Aliases, want)
		}
	}
	if data := newCompareDataCmd(); len(data.Aliases) != 0 {
		t.Errorf("data aliases = %v, want none", data.Aliases)
	}
}

// TestCompareSubcommandFlagScope checks the flag split is real, not hidden:
// an out-of-scope flag must be absent so pflag rejects it as unknown, never
// accepted-and-ignored. The common set stays available on both subcommands.
func TestCompareSubcommandFlagScope(t *testing.T) {
	obj := newCompareObjectCmd()
	data := newCompareDataCmd()

	common := []string{"table", "to-table", "output", "fail-on-diff", "show-same", "ignore-columns"}
	for _, name := range common {
		if obj.Flags().Lookup(name) == nil {
			t.Errorf("table missing common flag --%s", name)
		}
		if data.Flags().Lookup("table") == nil || data.Flags().Lookup(name) == nil {
			t.Errorf("data missing common flag %q", name)
		}
	}

	// --data is bare-compare-only; neither subcommand owns it.
	if obj.Flags().Lookup("data") != nil {
		t.Error("table must not register --data")
	}
	if data.Flags().Lookup("data") != nil {
		t.Error("data must not register --data")
	}
	// Structure-only switches belong to object, not data.
	if obj.Flags().Lookup("header") == nil || obj.Flags().Lookup("ignore-attrs") == nil {
		t.Error("table missing structure flags --header/--ignore-attrs")
	}
	if data.Flags().Lookup("header") != nil {
		t.Error("data must not register structure-only --header")
	}
	if data.Flags().Lookup("ignore-attrs") != nil {
		t.Errorf("data must not register structure-only --ignore-attrs")
	}
	// The bare command is a pure parent now: it owns no comparison flags at all.
	// Every flag lives on exactly one subcommand, so there is a single spelling
	// for each check and no legacy combined path to keep in sync.
	bare := newCompareCmd()
	for _, name := range []string{"data", "header", "ignore-attrs", "table", "to-table", "fail-on-diff"} {
		if bare.Flags().Lookup(name) != nil {
			t.Errorf("bare compare must be a pure parent, but still has --%s", name)
		}
	}
}

// TestCompareBareCommandIsPureParent pins the bare-invocation contract: with no
// subcommand the parent is a usage error that names both choices and never
// dials a database; an unknown argument is rejected as such.
func TestCompareBareCommandIsPureParent(t *testing.T) {
	bare := newCompareCmd()
	if bare.RunE == nil {
		t.Fatal("bare compare has no RunE to dispatch with")
	}
	if err := bare.RunE(bare, nil); err == nil || !strings.Contains(err.Error(), "table") || !strings.Contains(err.Error(), "data") {
		t.Errorf("bare compare no-arg error = %v, want a hint naming table and data", err)
	}
	if err := bare.RunE(bare, []string{"bogus"}); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("bare compare unknown-arg error = %v, want it to name the bad argument", err)
	}
}

// TestCompareSubcommandUnknownFlag checks pflag rejects an out-of-scope flag with
// an unknown-flag error (not a silent ignore) on the table subcommand.
func TestCompareSubcommandUnknownFlag(t *testing.T) {
	obj := newCompareObjectCmd()
	if err := obj.Flags().Parse([]string{"--data"}); err == nil {
		t.Error("compare table unexpectedly accepts --data")
	} else if !strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("want unknown-flag error, got %q", err)
	}
}

// TestRenderDataPinsVerdict checks the standalone data report carries only a
// data verdict line and the shared digest block, never a structural summary.
func TestRenderData(t *testing.T) {
	left := compare.Table{Engine: "mysql", Schema: "db1", Name: "users"}
	right := compare.Table{Engine: "pg", Schema: "db2", Name: "users"}
	digest := compare.DataComparison{
		Left:  compare.DataDigest{Rows: 10, Digest: "aaaa"},
		Right: compare.DataDigest{Rows: 9, Digest: "bbbb"},
		Same:  false,
		Cols:  []string{"id", "name"},
	}
	var sb strings.Builder
	if err := compare.RenderData(&sb, left, right, digest); err != nil {
		t.Fatalf("RenderData: %v", err)
	}
	out := sb.String()
	for _, want := range []string{"compare data mysql/db1.users  vs  pg/db2.users", "10 rows, aaaa", "9 rows, bbbb", "DIFFER", "Data digests differ.", "2 shared columns"} {
		if !strings.Contains(out, want) {
			t.Errorf("data report missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "LEVEL") || strings.Contains(out, "ATTRIBUTE") {
		t.Error("data report must not contain the structural field table")
	}
}

// TestCompareDataScopeConfig checks the data subcommand never registers the
// structure-only switches, while table keeps them; both keep ignore-columns.
func TestCompareDataScopeConfig(t *testing.T) {
	objCfg := config.NewCompareConfig()
	objCmd := &cobra.Command{Use: "table"}
	registerCompareObjectFlags(objCmd, objCfg)

	dataCfg := config.NewCompareConfig()
	dataCmd := &cobra.Command{Use: "data"}
	registerCompareDataFlags(dataCmd, dataCfg)

	for _, f := range []string{"header", "ignore-attrs", "data"} {
		if dataCmd.Flags().Lookup(f) != nil {
			t.Errorf("data command has out-of-scope flag %q", f)
		}
		if objCmd.Flags().Lookup(f) != nil && f == "data" {
			t.Errorf("table command must not have --data")
		}
	}
	for _, f := range []string{"table", "to-table", "ignore-columns", "fail-on-diff", "show-same", "output"} {
		if dataCmd.Flags().Lookup(f) == nil {
			t.Errorf("data command missing common flag %q", f)
		}
		if objCmd.Flags().Lookup(f) == nil {
			t.Errorf("table command missing common flag %q", f)
		}
	}
}

// TestCompareDefinitionSubcommands pins the six definition-comparison
// subcommands: each short name and its full alias resolve to the same command,
// and the definition flag scope drops every structure/data-only flag.
func TestCompareDefinitionSubcommands(t *testing.T) {
	defs := []struct{ short, full string }{
		{"sch", "schema"}, {"vws", "view"}, {"trg", "trigger"},
		{"evt", "event"}, {"prc", "procedure"}, {"fcn", "function"},
	}
	parent, _, err := rootCmd.Find([]string{"compare"})
	if err != nil {
		t.Fatalf("Find(compare): %v", err)
	}
	for _, d := range defs {
		for _, name := range []string{d.short, d.full} {
			leaf, _, err := parent.Find([]string{name})
			if err != nil {
				t.Errorf("Find(compare %s): %v", name, err)
				continue
			}
			if leaf.Name() != d.short {
				t.Errorf("compare %s resolved to %q, want %q", name, leaf.Name(), d.short)
			}
		}
		// The definition scope carries only connection + table/to-table +
		// fail-on-diff/show-same/output. No structure or data flags.
		cmd := newCompareDefinitionCmd(mustShowKind(d.short))
		for _, gone := range []string{"ignore-columns", "ignore-attrs", "header", "data"} {
			if cmd.Flags().Lookup(gone) != nil {
				t.Errorf("compare %s has out-of-scope flag --%s", d.short, gone)
			}
		}
		for _, need := range []string{"table", "to-table", "fail-on-diff", "show-same", "output", "messages"} {
			if cmd.Flags().Lookup(need) == nil {
				t.Errorf("compare %s missing flag --%s", d.short, need)
			}
		}
	}
	// table is NOT a definition subcommand — it keeps the typed comparison.
	if leaf, _, _ := parent.Find([]string{"table"}); leaf.Name() != "table" {
		t.Errorf("compare table resolved to %q", leaf.Name())
	}
}

// mustShowKind resolves a show kind short name, failing the test on a bad key.
func mustShowKind(short string) show.Kind {
	k, ok := show.Lookup(short)
	if !ok {
		panic("unknown show kind: " + short)
	}
	return k
}
