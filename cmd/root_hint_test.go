package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/imex/internal/common"
)

// resetFlagState clears every flag back to its default between root-level
// parse failures, since the command tree is package-level and parsed values
// (notably the root's bool --help) outlive one Execute call.
func resetFlagState(t *testing.T) {
	t.Helper()
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
			fs.VisitAll(func(f *pflag.Flag) {
				_ = f.Value.Set(f.DefValue)
				f.Changed = false
			})
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
}

// TestRootCommandExplainsMissingSubcommand pins the hint on root-level usage
// failures. Running connection/query options before a subcommand used to fail
// with pflag's raw message ("unknown shorthand flag: '1' in -18.1.1.1", from
// -h being the root's bool help flag) or cobra's terse unknown command, neither
// of which names the missing subcommand or the -h help/host split. Root flag
// errors must keep the original message and append the one-clause hint; leaf
// and other commands must not receive it.
func TestRootCommandExplainsMissingSubcommand(t *testing.T) {
	hint := rootSubcommandHint()
	const wantList = "available: catalog, compare, encrypt, exec, export, import, list, profile, show, sqlfuzz, version"
	if !strings.Contains(hint, wantList) {
		t.Errorf("root hint must enumerate the available subcommands:\n got %q\nwant substring %q", hint, wantList)
	}
	defer func() {
		resetFlagState(t)
		rootCmd.SetArgs(nil)
	}()

	cases := []struct {
		name      string
		args      []string
		wantError string
	}{
		{
			name:      "host attached to -h",
			args:      []string{"-h18.1.1.1", "-q", "select xx"},
			wantError: "-h is not defined on imex; " + hint,
		},
		{
			name:      "host separated from -h",
			args:      []string{"-h", "18.1.1.1", "-q", "select xx"},
			wantError: "-h is not defined on imex; " + hint,
		},
		{
			name:      "bare -h no longer means help",
			args:      []string{"-h"},
			wantError: "-h is not defined on imex; " + hint,
		},
		{
			name:      "query shorthand on root",
			args:      []string{"-q", "select xx"},
			wantError: "unknown shorthand flag: 'q' in -q; " + hint,
		},
		{
			name:      "long host flag on root",
			args:      []string{"--host", "18.1.1.1", "-q", "select xx"},
			wantError: "unknown flag: --host; " + hint,
		},
		{
			name:      "help shorthand is unchanged apart from the hint",
			args:      []string{"-?"},
			wantError: "unknown shorthand flag: '?' in -?; " + hint,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlagState(t)
			rootCmd.SetArgs(tc.args)
			err := rootCmd.Execute()
			if err == nil {
				t.Fatal("expected an error")
			}
			if !common.IsUsageError(err) {
				t.Errorf("expected a UsageError (exit 2), got %T: %v", err, err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("unexpected error:\n got %q\nwant %q", err.Error(), tc.wantError)
			}
		})
	}

	// A root persistent flag with a bad value is not a missing subcommand, so
	// pflag's value error must pass through untouched.
	resetFlagState(t)
	rootCmd.SetArgs([]string{"--error-stack=maybe"})
	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for a bad bool value")
	}
	if strings.Contains(err.Error(), hint) {
		t.Errorf("value error must not carry the subcommand hint: %q", err.Error())
	}
}

// TestHelpFlagNeverUsesH pins the CLI-wide convention: -h means --host wherever
// it exists (and help is -? there), while every command without a host flag
// accepts only the long --help. No command may bind -h to help, because it is
// too easily mistaken for --host.
func TestHelpFlagNeverUsesH(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Flags().Lookup("help") == nil {
			c.InitDefaultHelpFlag()
		}
		helpFlag := c.Flags().Lookup("help")
		if helpFlag == nil {
			t.Errorf("%s: no help flag", c.CommandPath())
			return
		}
		host := c.Flags().Lookup("host")
		switch {
		case host != nil:
			if host.Shorthand != "h" {
				t.Errorf("%s: host shorthand = %q, want h", c.CommandPath(), host.Shorthand)
			}
			if helpFlag.Shorthand != "?" {
				t.Errorf("%s: host-owning command must keep -? for help, got %q", c.CommandPath(), helpFlag.Shorthand)
			}
		default:
			if helpFlag.Shorthand != "" {
				t.Errorf("%s: no host flag, so help must be --help only; got shorthand %q", c.CommandPath(), helpFlag.Shorthand)
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(rootCmd)
}

// TestExecuteExplainsRootUnknownCommand covers cobra's Find-phase rejection of
// an unmatched root positional, e.g. a bare name or SQL text typed where a
// subcommand belongs: `unknown command ... for "imex"` never reaches the flag
// parser, so Execute decorates it with the same hint. A near-miss subcommand
// with a cobra "Did you mean this?" suggestion is left as is.
func TestExecuteExplainsRootUnknownCommand(t *testing.T) {
	hint := rootSubcommandHint()
	defer func() {
		resetFlagState(t)
		rootCmd.SetArgs(nil)
	}()

	resetFlagState(t)
	rootCmd.SetArgs([]string{"18.1.1.1", "-q", "select xx"})
	err := Execute()
	if err == nil {
		t.Fatal("expected an error")
	}
	want := `unknown command "18.1.1.1" for "imex"; ` + hint
	if err.Error() != want {
		t.Errorf("unexpected error:\n got %q\nwant %q", err.Error(), want)
	}
	if !common.IsUsageError(err) {
		t.Errorf("expected a UsageError (exit 2), got %T: %v", err, err)
	}

	resetFlagState(t)
	rootCmd.SetArgs([]string{"expor"})
	err = Execute()
	if err == nil {
		t.Fatal("expected an error for a near-miss subcommand")
	}
	if !strings.Contains(err.Error(), "Did you mean this?") {
		t.Errorf("suggestion error expected, got %q", err.Error())
	}
	if strings.Contains(err.Error(), hint) {
		t.Errorf("error with a suggestion must not append the hint: %q", err.Error())
	}
}
