package cmd

import (
	"strings"
	"testing"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// TestCompareAliasResolve pins the `cmp` shorthand for `compare`: it is a
// Cobra alias on the command, so `imex cmp ...` resolves to the same leaf with
// the canonical name `compare`. Like export/imp, the alias is not printed in
// --help, so the oracle `## compare` body stays byte-identical.
func TestCompareAliasResolve(t *testing.T) {
	cmd := newCompareCmd()
	if cmd.Name() != "compare" {
		t.Fatalf("compare canonical name = %q, want %q", cmd.Name(), "compare")
	}
	found := false
	for _, a := range cmd.Aliases {
		if a == "cmp" {
			found = true
		}
	}
	if !found {
		t.Fatalf("compare aliases = %v, want to include %q", cmd.Aliases, "cmp")
	}

	// Resolving the shorthand must reach the canonical command, so the version
	// banner, log fields and exit codes all use `compare`, never `cmp`.
	leaf, _, err := rootCmd.Find([]string{"cmp"})
	if err != nil {
		t.Fatalf("Find(cmp): %v", err)
	}
	if leaf.Name() != "compare" {
		t.Fatalf("cmp resolved to %q, want canonical %q", leaf.Name(), "compare")
	}
}

// compareEnvFlags parses args on the table subcommand's flag set and hands
// back the flags plus the config they bind to, so applyToConnEnv can be
// exercised in isolation. The connection flags are identical on every compare
// subcommand; table is used here as the concrete carrier.
func compareEnvFlags(t *testing.T, args ...string) (*cobra.Command, *config.CompareConfig) {
	t.Helper()
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{Use: "table"}
	registerCompareFlagsScoped(cmd, cfg, "help for compare table", compareScopeObject)
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatalf("parse %q: %v", args, err)
	}
	return cmd, cfg
}

// The right side reads seven IMEX_TO_* variables: the same six connection
// fields the left side reads from IMEX_*, plus the right table name. This pins
// both the fill-in and the order the names appear in the log report.
func TestToConnEnvFillsRightSide(t *testing.T) {
	t.Setenv("IMEX_TO_ENGINE", "pg")
	t.Setenv("IMEX_TO_HOST", "db.internal")
	t.Setenv("IMEX_TO_PORT", "5432")
	t.Setenv("IMEX_TO_USER", "svc")
	t.Setenv("IMEX_TO_PASSWORD", "s3cr3t")
	t.Setenv("IMEX_TO_DATABASE", "mydb")
	t.Setenv("IMEX_TO_TABLE", "users")

	cmd, cfg := compareEnvFlags(t)
	rep, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Right.Engine != "pg" || cfg.Right.Host != "db.internal" || cfg.Right.Port != 5432 ||
		cfg.Right.User != "svc" || cfg.Right.Password != "s3cr3t" || cfg.Right.Database != "mydb" ||
		cfg.RightTable != "users" {
		t.Errorf("environment did not fill the right side: %+v, table=%q", cfg.Right, cfg.RightTable)
	}
	want := []string{"IMEX_TO_ENGINE", "IMEX_TO_HOST", "IMEX_TO_PORT", "IMEX_TO_USER",
		"IMEX_TO_PASSWORD", "IMEX_TO_DATABASE", "IMEX_TO_TABLE"}
	if strings.Join(rep.used, ",") != strings.Join(want, ",") {
		t.Errorf("used = %v, want %v", rep.used, want)
	}
	// The left side must stay untouched: a right-side variable never redirects
	// the left endpoint of a cross-engine compare.
	if cfg.Left.Engine != "" || cfg.LeftTable != "" {
		t.Errorf("right env leaked into left side: %+v table=%q", cfg.Left, cfg.LeftTable)
	}
}

// Same precedence as the left side: a typed --to-* flag wins over its IMEX_TO_*
// variable even when the typed value equals the built-in default, decided by
// Changed() only.
func TestToConnEnvExplicitFlagBeatsEnvironment(t *testing.T) {
	t.Setenv("IMEX_TO_ENGINE", "pg")
	t.Setenv("IMEX_TO_HOST", "db.internal")
	t.Setenv("IMEX_TO_PORT", "5432")
	t.Setenv("IMEX_TO_USER", "svc")
	t.Setenv("IMEX_TO_PASSWORD", "fromenv")
	t.Setenv("IMEX_TO_DATABASE", "fromenv_db")
	t.Setenv("IMEX_TO_TABLE", "fromenv_table")

	cmd, cfg := compareEnvFlags(t,
		"--to-engine", "mysql", "--to-host", "127.0.0.1", "--to-port", "3306",
		"--to-user", "root", "--to-password", "", "--to-database", "mydb", "--to-table", "t1")
	rep, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Right.Engine != "mysql" || cfg.Right.Host != "127.0.0.1" || cfg.Right.Port != 3306 ||
		cfg.Right.User != "root" || cfg.Right.Password != "" || cfg.Right.Database != "mydb" ||
		cfg.RightTable != "t1" {
		t.Errorf("environment overwrote explicit flags: %+v, table=%q", cfg.Right, cfg.RightTable)
	}
	if len(rep.used) != 0 {
		t.Errorf("used = %v; want empty", rep.used)
	}
}

// Blank variables are unset and stray spaces are trimmed, matching IMEX_*.
func TestToConnEnvBlankIsUnsetAndSpacesTrimmed(t *testing.T) {
	t.Setenv("IMEX_TO_HOST", "")
	t.Setenv("IMEX_TO_USER", "  svc  ")

	cmd, cfg := compareEnvFlags(t)
	rep, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Right.Host != "127.0.0.1" {
		t.Errorf("blank IMEX_TO_HOST = %q, want the flag default", cfg.Right.Host)
	}
	if cfg.Right.User != "svc" {
		t.Errorf("IMEX_TO_USER = %q, want it trimmed", cfg.Right.User)
	}
	if strings.Join(rep.used, ",") != "IMEX_TO_USER" {
		t.Errorf("used = %v, want IMEX_TO_USER only", rep.used)
	}
}

// IMEX_TO_PORT is range-checked where it is read, and the error names the
// variable that carried the bad value (not --port).
func TestToConnEnvPortMustBeValid(t *testing.T) {
	for _, tc := range []struct {
		value  string
		reject bool
	}{
		{"5432", false}, {"1", false}, {"65535", false},
		{"0", true}, {"65536", true}, {"abc", true}, {"", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("IMEX_TO_PORT", tc.value)
			cmd, cfg := compareEnvFlags(t)
			_, err := applyToConnEnv(cmd.Flags(), cfg)
			if tc.reject != (err != nil) {
				t.Fatalf("IMEX_TO_PORT=%q err = %v, want rejected: %v", tc.value, err, tc.reject)
			}
			if err == nil {
				return
			}
			if !common.IsUsageError(err) {
				t.Errorf("IMEX_TO_PORT=%q is a runtime error, not a usage error: %v", tc.value, err)
			}
			if !strings.Contains(err.Error(), "invalid IMEX_TO_PORT") {
				t.Errorf("error names the wrong source: %v", err)
			}
		})
	}
}

// The report carries names only: a password arriving as ENC:<...> must not be
// echoed into the log or --messages file.
func TestToConnEnvReportIsNamesOnly(t *testing.T) {
	cmd, cfg := compareEnvFlags(t)
	t.Setenv("IMEX_TO_PASSWORD", "ENC:/tmp/key:abcdef")
	rep, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(rep.used, ",") != "IMEX_TO_PASSWORD" {
		t.Errorf("used = %v, want only IMEX_TO_PASSWORD", rep.used)
	}
	if strings.Contains(strings.Join(rep.used, ","), "abcdef") {
		t.Errorf("report leaked a value: %v", rep.used)
	}
	if cfg.Right.Password != "ENC:/tmp/key:abcdef" {
		t.Errorf("password = %q", cfg.Right.Password)
	}
}

// A comma list in IMEX_TO_PORT is kept raw in PortSpec, just like IMEX_PORT,
// for resolveConnectionAddrs to pair with a multi-host IMEX_TO_HOST.
func TestToConnEnvPortListKeptRaw(t *testing.T) {
	t.Setenv("IMEX_TO_HOST", "h1,h2")
	t.Setenv("IMEX_TO_PORT", "5432,5433")
	cmd, cfg := compareEnvFlags(t)
	if _, err := applyToConnEnv(cmd.Flags(), cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Like IMEX_PORT, the comma list is kept raw in PortSpec; Port still holds
	// the flag default here, and resolveConnectionAddrs folds the list into
	// one endpoint per host (setting Port to the first).
	if cfg.Right.PortSpec != "5432,5433" {
		t.Errorf("PortSpec=%q, want raw list", cfg.Right.PortSpec)
	}
	if err := resolveConnectionAddrs(&cfg.Right); err != nil {
		t.Fatalf("resolveConnectionAddrs: %v", err)
	}
	if len(cfg.Right.Addrs) != 2 {
		t.Errorf("Addrs = %v, want two endpoints", cfg.Right.Addrs)
	}
	if cfg.Right.Port != 5432 {
		t.Errorf("Port = %d, want first endpoint port 5432", cfg.Right.Port)
	}
}

// The right-side port default must not clobber a value that came from the
// environment or an explicit flag — the mirror of applyEnginePort on the left.
func TestApplyToEnginePortPrecedence(t *testing.T) {
	pgEngine := backend.Engine("pg")
	pg := backend.Must(pgEngine)

	t.Run("engine default when nothing named", func(t *testing.T) {
		t.Setenv("IMEX_TO_PORT", "")
		cmd, cfg := compareEnvFlags(t)
		cfg.Right.Port = 3306 // the left side's seed
		applyToEnginePort(cmd, &cfg.Right, pgEngine)
		if cfg.Right.Port != pg.DefaultPort() {
			t.Errorf("Port = %d, want engine default %d", cfg.Right.Port, pg.DefaultPort())
		}
	})

	t.Run("env port wins over engine default", func(t *testing.T) {
		t.Setenv("IMEX_TO_PORT", "6543")
		cmd, cfg := compareEnvFlags(t)
		if _, err := applyToConnEnv(cmd.Flags(), cfg); err != nil {
			t.Fatalf("applyToConnEnv: %v", err)
		}
		applyToEnginePort(cmd, &cfg.Right, pgEngine)
		if cfg.Right.Port != 6543 {
			t.Errorf("Port = %d, want env 6543 (not clobbered by engine default)", cfg.Right.Port)
		}
	})

	t.Run("explicit flag wins over engine default", func(t *testing.T) {
		t.Setenv("IMEX_TO_PORT", "")
		cmd, cfg := compareEnvFlags(t, "--to-port", "7777")
		applyToEnginePort(cmd, &cfg.Right, pgEngine)
		if cfg.Right.Port != 7777 {
			t.Errorf("Port = %d, want explicit 7777", cfg.Right.Port)
		}
	})
}

// TestFailOnDiffFlag pins the new CI gate: the flag is registered on compare
// (and therefore on its cmp alias), defaults to off for backward compatibility,
// and becomes true only when explicitly set.
func TestFailOnDiffFlag(t *testing.T) {
	t.Run("default off", func(t *testing.T) {
		_, cfg := compareEnvFlags(t)
		if cfg.FailOnDiff {
			t.Error("FailOnDiff = true by default, want false (backward compatible)")
		}
	})
	t.Run("explicit on", func(t *testing.T) {
		_, cfg := compareEnvFlags(t, "--fail-on-diff")
		if !cfg.FailOnDiff {
			t.Error("--fail-on-diff did not set FailOnDiff")
		}
	})
	// The alias must reach the table subcommand, which owns --fail-on-diff.
	leaf, _, err := rootCmd.Find([]string{"cmp", "table", "--fail-on-diff"})
	if err != nil {
		t.Fatalf("Find(cmp table --fail-on-diff): %v", err)
	}
	if leaf.Flags().Lookup("fail-on-diff") == nil {
		t.Error("cmp table has no --fail-on-diff flag")
	}
}

// TestShowSameFlag pins --show-same as a view-only switch: registered on
// compare (and its cmp alias), default off for backward compatibility, and
// deliberately not wired to any IMEX_* variable.
func TestShowSameFlag(t *testing.T) {
	t.Run("default off", func(t *testing.T) {
		_, cfg := compareEnvFlags(t)
		if cfg.ShowSame {
			t.Error("ShowSame = true by default, want false (backward compatible)")
		}
	})
	t.Run("explicit on", func(t *testing.T) {
		_, cfg := compareEnvFlags(t, "--show-same")
		if !cfg.ShowSame {
			t.Error("--show-same did not set ShowSame")
		}
		if cfg.FailOnDiff {
			t.Error("--show-same must not touch FailOnDiff")
		}
	})
	leaf, _, err := rootCmd.Find([]string{"cmp", "table", "--show-same"})
	if err != nil {
		t.Fatalf("Find(cmp table --show-same): %v", err)
	}
	if leaf.Flags().Lookup("show-same") == nil {
		t.Error("cmp table has no --show-same flag")
	}
}

// TestIgnoreFlags pins both ignore lists: StringSlice parsing accepts comma
// separated and repeated forms, an unknown attribute is a usage error rather
// than a silent no-op, and the cmp alias carries both flags.
func TestIgnoreFlags(t *testing.T) {
	t.Run("parse comma and repeated", func(t *testing.T) {
		_, cfg := compareEnvFlags(t,
			"--ignore-columns", "ID,name", "--ignore-columns", " email ",
			"--ignore-attrs", "comment,Charset")
		wantCols := []string{"ID", "name", " email "}
		if len(cfg.IgnoreColumns) != len(wantCols) {
			t.Fatalf("IgnoreColumns = %v, want %v", cfg.IgnoreColumns, wantCols)
		}
		for i := range wantCols {
			if cfg.IgnoreColumns[i] != wantCols[i] {
				t.Errorf("IgnoreColumns[%d] = %q, want %q", i, cfg.IgnoreColumns[i], wantCols[i])
			}
		}
		if len(cfg.IgnoreAttrs) != 2 || cfg.IgnoreAttrs[0] != "comment" || cfg.IgnoreAttrs[1] != "Charset" {
			t.Errorf("IgnoreAttrs = %v, want [comment Charset]", cfg.IgnoreAttrs)
		}
	})
	t.Run("unknown attr is a usage error", func(t *testing.T) {
		cfg := config.NewCompareConfig()
		cmd := &cobra.Command{Use: "table"}
		registerCompareFlagsScoped(cmd, cfg, "help for compare table", compareScopeObject)
		if err := cmd.Flags().Parse([]string{"--ignore-attrs", "comments"}); err != nil {
			t.Fatalf("parse: %v", err)
		}
		err := validateCompareConfig(cfg)
		if err == nil || !strings.Contains(err.Error(), "invalid --ignore-attrs") {
			t.Errorf("validateCompareConfig with unknown attr = %v, want usage error", err)
		}
	})
	t.Run("compat alias reaches table subcommand with both flags", func(t *testing.T) {
		// The bare command is a pure parent now; ignore flags live on table.
		// The old `object` name is a compatibility alias and must still resolve.
		leaf, _, err := rootCmd.Find([]string{"cmp", "object", "--ignore-columns", "id", "--ignore-attrs", "comment"})
		if err != nil {
			t.Fatalf("Find(cmp object --ignore-*): %v", err)
		}
		if leaf.Name() != "table" {
			t.Fatalf("resolved to %q, want table", leaf.Name())
		}
		for _, name := range []string{"ignore-columns", "ignore-attrs"} {
			if leaf.Flags().Lookup(name) == nil {
				t.Errorf("cmp object (compat alias) has no --%s flag", name)
			}
		}
	})
	// No IMEX_* variable backs either list: an env name is deliberately absent.
}

// TestDataFlagRemoved pins the split's core contract: the legacy --data switch
// is gone from the whole compare family (bare command, alias and both
// subcommands). Full-table digest comparison is now the standalone `compare
// data` subcommand, so there is no combined path left to keep in sync.
func TestDataFlagRemoved(t *testing.T) {
	entries := [][]string{{"compare"}, {"cmp"}, {"compare", "object"}, {"cmp", "obj"}, {"compare", "data"}, {"cmp", "data"}}
	for _, path := range entries {
		leaf, _, err := rootCmd.Find(path)
		if err != nil {
			t.Errorf("Find(%v): %v", path, err)
			continue
		}
		if leaf.Flags().Lookup("data") != nil {
			t.Errorf("%v still has a --data flag", path)
		}
	}
	// The data comparison still exists — just as a subcommand, with its own
	// fail-on-diff gate rather than a boolean flag on the structure report.
	data, _, err := rootCmd.Find([]string{"compare", "data"})
	if err != nil || data.Name() != "data" {
		t.Fatalf("compare data did not resolve: leaf=%v err=%v", data.Name(), err)
	}
	if data.Flags().Lookup("fail-on-diff") == nil {
		t.Error("compare data lost its --fail-on-diff gate")
	}
}

// TestDifferencesErrorSignal pins the exit-code-3 signal: it is recognised
// through wrapping, is not a usage error, and reports the diff count.
func TestDifferencesErrorSignal(t *testing.T) {
	sig := &common.DifferencesError{Diff: 7}
	if !common.IsDifferencesError(sig) {
		t.Error("bare DifferencesError not recognised")
	}
	wrapped := errors.Wrap(sig, "compare")
	if !common.IsDifferencesError(wrapped) {
		t.Error("wrapped DifferencesError not recognised")
	}
	if common.IsUsageError(wrapped) {
		t.Error("DifferencesError must not be a usage error (would exit 2)")
	}
	if !strings.Contains(wrapped.Error(), "7 diff") {
		t.Errorf("error text %q does not carry the diff count", wrapped.Error())
	}
}
