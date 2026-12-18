package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func TestZhLocaleEnabled(t *testing.T) {
	cases := []struct {
		name        string
		lcAll, lang string
		setLCAll    bool
		want        bool
	}{
		{"zh_CN.UTF-8", "", "zh_CN.UTF-8", false, true},
		{"zh_CN", "", "zh_CN", false, true},
		{"zh_CN.GBK", "", "zh_CN.GBK", false, true},
		{"zh_CN@euro", "", "zh_CN@euro", false, true},
		{"lowercase zh_cn", "", "zh_cn.UTF-8", false, true},
		{"LC_ALL overrides LANG", "zh_CN.UTF-8", "en_US.UTF-8", true, true},
		{"LC_ALL en overrides LANG zh", "en_US.UTF-8", "zh_CN.UTF-8", true, false},
		{"LC_ALL C overrides LANG zh", "C", "zh_CN.UTF-8", true, false},
		{"LC_ALL POSIX overrides LANG zh", "POSIX", "zh_CN.UTF-8", true, false},
		{"LC_ALL empty falls back LANG", "", "zh_CN.UTF-8", true, true},
		{"zh_TW not matched", "", "zh_TW.UTF-8", false, false},
		{"zh_HK not matched", "", "zh_HK.UTF-8", false, false},
		{"bare zh not matched", "", "zh", false, false},
		{"zh_SG not matched", "", "zh_SG.UTF-8", false, false},
		{"en_US not matched", "", "en_US.UTF-8", false, false},
		{"empty locale", "", "", false, false},
		{"C locale", "C", "C", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LANG", tc.lang)
			if tc.setLCAll {
				t.Setenv("LC_ALL", tc.lcAll)
			} else {
				t.Setenv("LC_ALL", "")
			}
			if got := zhLocaleEnabled(); got != tc.want {
				t.Errorf("zhLocaleEnabled() = %v, want %v (LC_ALL=%q LANG=%q)", got, tc.want, tc.lcAll, tc.lang)
			}
		})
	}
}

// TestZhTranslationCoversCommandTree asserts that every help-visible English
// string in the command tree has a Chinese translation, so the Chinese help
// page is complete rather than half-translated. "help for <name>" flags are
// translated by rule and are exempt.
func TestZhTranslationCoversCommandTree(t *testing.T) {
	rootCmd.InitDefaultHelpCmd()
	seenFlags := map[*pflag.Flag]bool{}
	var missing []string
	check := func(s, where string) {
		if s == "" {
			return
		}
		if _, ok := zhText[s]; ok || strings.HasPrefix(s, "help for ") {
			return
		}
		missing = append(missing, where+": "+s)
	}
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		check(c.Short, c.CommandPath()+" Short")
		check(c.Long, c.CommandPath()+" Long")
		check(c.Example, c.CommandPath()+" Example")
		fsList := []*pflag.FlagSet{c.Flags(), c.PersistentFlags(), c.LocalFlags()}
		for _, fs := range fsList {
			if fs == nil {
				continue
			}
			fs.VisitAll(func(f *pflag.Flag) {
				if seenFlags[f] {
					return
				}
				seenFlags[f] = true
				check(f.Usage, c.CommandPath()+" --"+f.Name)
			})
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
	if len(missing) > 0 {
		t.Errorf("untranslated help strings (%d):\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

// TestEnglishPathShowsAliasesWithoutTranslation verifies that with a non-Chinese
// locale, localizeHelp leaves all help text in English but installs the alias-
// bearing English usage template (aliases are shown in every locale), and that
// restore puts everything back.
func TestEnglishPathShowsAliasesWithoutTranslation(t *testing.T) {
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_ALL", "")
	beforeShort := rootCmd.Short
	beforeLong := rootCmd.Long
	beforeUsage := rootCmd.UsageTemplate()
	restore := localizeHelp(rootCmd)
	if rootCmd.Short != beforeShort || rootCmd.Long != beforeLong {
		t.Fatal("English locale must not translate command text")
	}
	if rootCmd.UsageTemplate() == beforeUsage {
		t.Fatal("English locale must install the alias-bearing usage template")
	}
	if !strings.Contains(rootCmd.UsageTemplate(), "cmdLabel") {
		t.Fatal("English usage template must render aliases via cmdLabel")
	}
	restore()
	if rootCmd.Short != beforeShort || rootCmd.Long != beforeLong || rootCmd.UsageTemplate() != beforeUsage {
		t.Fatal("restore did not put the English tree and templates back")
	}
}

// TestCmdLabelAlignsAliases checks that cmdLabel pads names to the widest
// sibling label, keeping the Short column aligned when aliases are present.
func TestCmdLabelAlignsAliases(t *testing.T) {
	var cmpCmd, versionCmd *cobra.Command
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Name() == "compare" && c.HasParent() && c.Parent() == rootCmd {
			cmpCmd = c
		}
		if c.Name() == "version" && c.HasParent() && c.Parent() == rootCmd {
			versionCmd = c
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
	if cmpCmd == nil || versionCmd == nil {
		t.Fatal("compare/version commands not found")
	}
	// "compare, cmp" is the widest root label; both labels pad to the same width.
	a, b := cmdLabel(cmpCmd), cmdLabel(versionCmd)
	if len(a) != len(b) {
		t.Errorf("cmdLabel widths differ: compare=%q (%d) version=%q (%d)", a, len(a), b, len(b))
	}
	if !strings.Contains(a, "cmp") {
		t.Errorf("cmdLabel(compare) = %q, want to include cmp alias", a)
	}
}

// TestChinesePathLocalizesAndRestores verifies the Chinese path swaps text and
// templates, and that restore puts everything back.
func TestChinesePathLocalizesAndRestores(t *testing.T) {
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("LC_ALL", "")
	beforeShort := rootCmd.Short
	beforeUsage := rootCmd.UsageTemplate()
	restore := localizeHelp(rootCmd)
	if rootCmd.Short == beforeShort {
		t.Error("Chinese locale did not localize root Short")
	}
	if rootCmd.UsageTemplate() == beforeUsage {
		t.Error("Chinese locale did not install Chinese usage template")
	}
	restore()
	if rootCmd.Short != beforeShort {
		t.Error("restore did not put root Short back")
	}
	if rootCmd.UsageTemplate() != beforeUsage {
		t.Error("restore did not put usage template back")
	}
}

// TestZhNameShowsAliases checks the template helper that renders command names
// with their aliases in the Chinese Available Commands list.
func TestZhNameShowsAliases(t *testing.T) {
	var cmpCmd *cobra.Command
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Name() == "compare" && c.HasParent() && c.Parent() == rootCmd {
			cmpCmd = c
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
	if cmpCmd == nil {
		t.Fatal("compare command not found")
	}
	got := zhName(cmpCmd)
	if !strings.Contains(got, "compare") || !strings.Contains(got, "cmp") {
		t.Errorf("zhName(compare) = %q, want to include compare and cmp", got)
	}
	// A command without aliases renders just its name.
	if got := zhName(versionCmd); got != "version" {
		t.Errorf("zhName(version) = %q, want version", got)
	}
}
