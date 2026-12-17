package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
)

// TestCompareSubcommandTree pins the command tree: the bare compare (and its
// cmp alias) keeps its identity, while object/obj/data resolve to standalone
// subcommands. This is the contract the split is built on.
func TestCompareSubcommandTree(t *testing.T) {
	cases := []struct {
		path []string
		want string
	}{
		{[]string{"compare"}, "compare"},
		{[]string{"cmp"}, "compare"},
		{[]string{"compare", "object"}, "object"},
		{[]string{"compare", "obj"}, "object"},
		{[]string{"compare", "data"}, "data"},
		{[]string{"cmp", "object"}, "object"},
		{[]string{"cmp", "obj"}, "object"},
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

// TestCompareSubcommandAliases checks object advertises obj as an alias, and
// that data has no alias (two names for one command are enough).
func TestCompareSubcommandAliases(t *testing.T) {
	obj := newCompareObjectCmd()
	found := false
	for _, a := range obj.Aliases {
		if a == "obj" {
			found = true
		}
	}
	if !found {
		t.Errorf("object aliases = %v, want obj", obj.Aliases)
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
			t.Errorf("object missing common flag --%s", name)
		}
		if data.Flags().Lookup("table") == nil || data.Flags().Lookup(name) == nil {
			t.Errorf("data missing common flag %q", name)
		}
	}

	// --data is bare-compare-only; neither subcommand owns it.
	if obj.Flags().Lookup("data") != nil {
		t.Error("object must not register --data")
	}
	if data.Flags().Lookup("data") != nil {
		t.Error("data must not register --data")
	}
	// Structure-only switches belong to object, not data.
	if obj.Flags().Lookup("header") == nil || obj.Flags().Lookup("ignore-attrs") == nil {
		t.Error("object missing structure flags --header/--ignore-attrs")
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
	if err := bare.RunE(bare, nil); err == nil || !strings.Contains(err.Error(), "object") || !strings.Contains(err.Error(), "data") {
		t.Errorf("bare compare no-arg error = %v, want a hint naming object and data", err)
	}
	if err := bare.RunE(bare, []string{"bogus"}); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("bare compare unknown-arg error = %v, want it to name the bad argument", err)
	}
}

// TestCompareSubcommandUnknownFlag checks pflag rejects an out-of-scope flag with
// an unknown-flag error (not a silent ignore) on the object subcommand.
func TestCompareSubcommandUnknownFlag(t *testing.T) {
	obj := newCompareObjectCmd()
	if err := obj.Flags().Parse([]string{"--data"}); err == nil {
		t.Error("compare object unexpectedly accepts --data")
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
// structure-only switches, while object keeps them; both keep ignore-columns.
func TestCompareDataScopeConfig(t *testing.T) {
	objCfg := config.NewCompareConfig()
	objCmd := &cobra.Command{Use: "object"}
	registerCompareObjectFlags(objCmd, objCfg)

	dataCfg := config.NewCompareConfig()
	dataCmd := &cobra.Command{Use: "data"}
	registerCompareDataFlags(dataCmd, dataCfg)

	for _, f := range []string{"header", "ignore-attrs", "data"} {
		if dataCmd.Flags().Lookup(f) != nil {
			t.Errorf("data command has out-of-scope flag %q", f)
		}
		if objCmd.Flags().Lookup(f) != nil && f == "data" {
			t.Errorf("object command must not have --data")
		}
	}
	for _, f := range []string{"table", "to-table", "ignore-columns", "fail-on-diff", "show-same", "output"} {
		if dataCmd.Flags().Lookup(f) == nil {
			t.Errorf("data command missing common flag %q", f)
		}
		if objCmd.Flags().Lookup(f) == nil {
			t.Errorf("object command missing common flag %q", f)
		}
	}
}
