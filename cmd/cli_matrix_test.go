package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// TestCLIMatrix runs a matrix of valid/invalid flag combinations.
// This test exercises the validation layer without requiring a real database.
func TestCLIMatrix(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantErr   bool
		errSubstr string
	}{
		// Valid combinations
		{
			name:    "valid export minimal",
			args:    []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1"},
			wantErr: false,
		},
		{
			name:    "valid export with batch-size 1 and pipeline-buffer 0",
			args:    []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--batch-size", "1", "--pipeline-buffer", "0"},
			wantErr: false,
		},
		{
			name:    "valid export with statement-size 100 and format sql",
			args:    []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--statement-size", "100"},
			wantErr: false,
		},
		{
			name:    "valid import minimal",
			args:    []string{"import", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.del", "-t", "users"},
			wantErr: false,
		},

		// Numeric boundary violations
		{
			name:      "batch-size 0 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--batch-size", "0"},
			wantErr:   true,
			errSubstr: "--batch-size",
		},
		{
			name:      "batch-size 100001 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--batch-size", "100001"},
			wantErr:   true,
			errSubstr: "--batch-size",
		},
		{
			name:      "pipeline-buffer -1 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--pipeline-buffer", "-1"},
			wantErr:   true,
			errSubstr: "--pipeline-buffer",
		},
		{
			name:      "pipeline-buffer 1025 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--pipeline-buffer", "1025"},
			wantErr:   true,
			errSubstr: "--pipeline-buffer",
		},
		{
			name:      "statement-size 0 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--statement-size", "0"},
			wantErr:   true,
			errSubstr: "--statement-size",
		},
		{
			name:      "statement-size 268435457 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--statement-size", "268435457"},
			wantErr:   true,
			errSubstr: "--statement-size",
		},
		{
			name:      "threads 0 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--threads", "0"},
			wantErr:   true,
			errSubstr: "--threads",
		},
		{
			name:      "threads 257 rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--threads", "257"},
			wantErr:   true,
			errSubstr: "--threads",
		},

		// Deleted options should be rejected as unknown
		{
			name:      "ssl-mode rejected as unknown",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--ssl-mode", "disabled"},
			wantErr:   true,
			errSubstr: "unknown flag",
		},
		{
			name:      "tenant rejected as unknown",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--tenant", "mytenant"},
			wantErr:   true,
			errSubstr: "unknown flag",
		},
		{
			name:      "codepage rejected as unknown",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--codepage", "utf8mb4"},
			wantErr:   true,
			errSubstr: "unknown flag",
		},
		{
			name:      "dec-pt rejected as unknown",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--dec-pt", "."},
			wantErr:   true,
			errSubstr: "unknown flag",
		},
		{
			name:      "strip-lzeros rejected as unknown",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--strip-lzeros"},
			wantErr:   true,
			errSubstr: "unknown flag",
		},

		// Format-specific option validation
		{
			name:      "format del with statement-size rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "-f", "del", "--statement-size", "100"},
			wantErr:   true,
			errSubstr: "--statement-size can only be used with --format sql",
		},
		{
			name:      "removed single-row-insert is an unknown flag",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--single-row-insert"},
			wantErr:   true,
			errSubstr: "unknown flag",
		},
		{
			name:      "removed --socket is an unknown flag",
			args:      []string{"export", "--socket", "/tmp/imex.sock", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1"},
			wantErr:   true,
			errSubstr: "unknown flag: --socket",
		},
		{
			name:      "removed -S shorthand is an unknown shorthand flag",
			args:      []string{"import", "-S", "/tmp/imex.sock", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.del", "-t", "users"},
			wantErr:   true,
			errSubstr: "unknown shorthand flag: 'S' in -S",
		},
		{
			name:    "valid export with extended-insert and format sql",
			args:    []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--extended-insert"},
			wantErr: false,
		},
		{
			name:      "format del with extended-insert rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "-f", "del", "--extended-insert"},
			wantErr:   true,
			errSubstr: "--extended-insert can only be used with --format sql",
		},
		{
			name:      "format parquet with extended-insert rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.parquet", "-q", "SELECT 1", "-f", "parquet", "--extended-insert"},
			wantErr:   true,
			errSubstr: "--extended-insert can only be used with --format sql",
		},
		{
			name:      "mode create is now an invalid mode",
			args:      []string{"import", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.del", "-t", "users", "--mode", "create", "-f", "del"},
			wantErr:   true,
			errSubstr: `invalid --mode "create": must be one of insert/insert_update/truncate`,
		},
		{
			name:      "mode replace is now an invalid mode",
			args:      []string{"import", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.del", "-t", "users", "--mode", "replace", "-f", "del"},
			wantErr:   true,
			errSubstr: `invalid --mode "replace": must be one of insert/insert_update/truncate`,
		},
		{
			name:      "global log-format bogus rejected",
			args:      []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "--log-format", "bogus"},
			wantErr:   true,
			errSubstr: "invalid --log-format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset global config to defaults
			*exportCfg = *newExportConfigForTest()
			*importCfg = *newImportConfigForTest()
			// logFormat is a package-level flag target: pflag only writes it when
			// the flag is given, so a case passing --log-format bogus would leave
			// that value in place for every following case.
			logFormat = "console"
			// cobra.Cmd.Flags().Changed() is per-Flag state and the command tree
			// is package-level, so a case that sets --statement-size would
			// otherwise still look "changed" to the next case.
			resetChangedFlags(exportCmd, importCmd, rootCmd)

			// Set up root command
			rootCmd.SetArgs(tt.args)

			// Capture error
			err := rootCmd.Execute()

			if tt.wantErr {
				if err == nil {
					t.Errorf("expected error containing %q, got nil", tt.errSubstr)
				} else if tt.errSubstr != "" && !strings.Contains(err.Error(), tt.errSubstr) {
					t.Errorf("expected error containing %q, got %q", tt.errSubstr, err.Error())
				}
			} else {
				// For valid cases, we expect the command to fail at the database connection stage,
				// not at validation. So we check that the error is NOT a validation error.
				if err != nil && strings.Contains(err.Error(), "invalid --") {
					t.Errorf("unexpected validation error: %v", err)
				}
			}
		})
	}
}

// validateOnly parses args on the export/import command and runs just the
// validation layer. Going through rootCmd.Execute() would open a database
// connection (and retry it) for every combination that validation accepts.
func validateOnly(t *testing.T, sub string, args []string) error {
	t.Helper()
	*exportCfg = *newExportConfigForTest()
	*importCfg = *newImportConfigForTest()
	// Both RunE bodies start by applying the --default-charset temp variable, so
	// a harness that skips it would validate a charset the command never uses.
	// The --compress temp variable is the same story: RunE resolves flag >
	// default into cfg.Compress before validating, so the harness must too.
	exportDefaultCharset = ""
	importDefaultCharset = ""
	exportCompress = ""
	importCompress = ""
	logFormat = "console"
	resetChangedFlags(exportCmd, importCmd, rootCmd)

	if sub == "export" {
		if err := exportCmd.Flags().Parse(args); err != nil {
			return err
		}
		if exportDefaultCharset != "" {
			exportCfg.DefaultCharset = exportDefaultCharset
		}
		exportCfg.Compress = resolveCompress(exportCompress, config.CompressionNone)
		return validateExportConfig(exportCmd, exportCfg)
	}
	if err := importCmd.Flags().Parse(args); err != nil {
		return err
	}
	if importDefaultCharset != "" {
		importCfg.DefaultCharset = importDefaultCharset
	}
	importCfg.Compress = resolveCompress(importCompress, "")
	return validateImportConfig(importCmd, importCfg)
}

// TestCLIDELFlagFormatValidation pins the symmetry with the SQL-only options:
// every DEL modifier must be accepted for --format del and rejected as a usage
// error for the other two formats, on both subcommands. Silently ignoring them
// is what let a user believe the file was laid out differently than it is.
func TestCLIDELFlagFormatValidation(t *testing.T) {
	// One sample value per DEL modifier; bool flags take no value.
	delFlags := []struct {
		name  string
		value string
	}{
		{"--char-del", "'"},
		{"--col-del", "@"},
		{"--row-del", `\r\n`},
		{"--escape", "\\"},
		{"--timestamp-fmt", "yyyy-MM-dd HH:mm"},
		{"--date-fmt", "dd/MM/yyyy"},
		{"--header", "off"},
	}

	bases := map[string][]string{
		"export": {"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.dat", "-q", "SELECT 1"},
		"import": {"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.dat", "-t", "users"},
	}

	for _, sub := range []string{"export", "import"} {
		for _, f := range delFlags {
			for _, format := range []string{"del", "sql", "parquet"} {
				args := append([]string{}, bases[sub]...)
				args = append(args, "-f", format)
				if f.value == "" {
					args = append(args, f.name)
				} else {
					args = append(args, f.name, f.value)
				}

				t.Run(sub+" "+f.name+" with --format "+format, func(t *testing.T) {
					err := validateOnly(t, sub, args)
					if format == "del" {
						if err != nil {
							t.Fatalf("legal combination rejected: %v", err)
						}
						return
					}
					want := f.name + " can only be used with --format del"
					if err == nil {
						t.Fatalf("expected usage error %q, got nil", want)
					}
					if !strings.Contains(err.Error(), want) {
						t.Errorf("expected error containing %q, got %q", want, err.Error())
					}
					if !common.IsUsageError(err) {
						t.Errorf("error %q must be a usage error (exit code 2)", err)
					}
				})
			}
		}
	}
}

// TestCLIParquetBlobEncodingRejected covers --format parquet's silent no-op:
// parquet stores binary columns natively, so --blob-encoding cannot change the
// output and must not be accepted quietly. The three values share one flag now;
// the old --hex-blob / --no-hex-blob pair is asserted gone in
// TestBlobEncodingReplacesTheFlagPair below.
func TestCLIParquetBlobEncodingRejected(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.dat", "-q", "SELECT 1"}

	for _, format := range []string{"del", "sql", "parquet"} {
		for _, value := range []string{"auto", "hex", "raw"} {
			args := append([]string{}, base...)
			args = append(args, "-f", format, "--blob-encoding", value)

			t.Run("export --blob-encoding "+value+" with --format "+format, func(t *testing.T) {
				err := validateOnly(t, "export", args)
				if format != "parquet" {
					if err != nil {
						t.Fatalf("legal combination rejected: %v", err)
					}
					return
				}
				want := "--blob-encoding cannot be used with --format parquet"
				if err == nil {
					t.Fatalf("expected usage error %q, got nil", want)
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error containing %q, got %q", want, err.Error())
				}
				if !common.IsUsageError(err) {
					t.Errorf("error %q must be a usage error (exit code 2)", err)
				}
			})
		}
	}
}

// TestBlobEncodingReplacesTheFlagPair pins the rename: the two mutually
// exclusive booleans are gone, the three-way value is the only spelling, and an
// invalid value is a usage error built from the same registry the help reads.
func TestBlobEncodingReplacesTheFlagPair(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1"}

	// validateOnly parses the command's own FlagSet, so a removed flag shows up
	// as pflag's raw "unknown flag" error. In the real CLI rootCmd's
	// SetFlagErrorFunc(flagErrorUsage) wraps that into a usage error (exit 2);
	// here we only need to prove the spelling no longer exists, exactly as
	// TestCLINoHeaderIsUnknown does.
	for _, old := range []string{"--hex-blob", "--no-hex-blob"} {
		t.Run("old "+old+" is gone", func(t *testing.T) {
			err := validateOnly(t, "export", append(append([]string{}, base...), old))
			if err == nil || !strings.Contains(err.Error(), "unknown flag: "+old) {
				t.Fatalf("%s must be an unknown flag, got %v", old, err)
			}
		})
	}

	// One option cannot contradict itself: the mutual-exclusion error is gone
	// and repeating the flag just takes the last value, like any string option.
	t.Run("no mutual exclusion", func(t *testing.T) {
		args := append(append([]string{}, base...), "--blob-encoding", "hex", "--blob-encoding", "raw")
		if err := validateOnly(t, "export", args); err != nil {
			t.Fatalf("repeating --blob-encoding must be legal: %v", err)
		}
	})

	t.Run("invalid value", func(t *testing.T) {
		args := append(append([]string{}, base...), "--blob-encoding", "bogus")
		err := validateOnly(t, "export", args)
		if err == nil {
			t.Fatal("expected a usage error for an unknown --blob-encoding value")
		}
		want := `invalid --blob-encoding "bogus": must be one of auto/hex/raw`
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q, got %q", want, err.Error())
		}
		if !common.IsUsageError(err) {
			t.Errorf("error %q must be a usage error (exit code 2)", err)
		}
	})

	t.Run("default is auto", func(t *testing.T) {
		if got := config.NewExportConfig().BlobEncoding; got != string(config.BlobEncodingAuto) {
			t.Errorf("default --blob-encoding = %q, want auto", got)
		}
	})
}

// TestCLIHeaderReplacesNoColNames pins the rename: --header=on/off is the one
// switch on export and import, and neither the old --no-col-names spelling nor
// the shorter --no-header tried earlier is kept as an alias. The value is
// validated like every other enumerated option.
func TestCLIHeaderReplacesNoColNames(t *testing.T) {
	bases := map[string][]string{
		"export": {"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.dat", "-q", "SELECT 1"},
		"import": {"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-i", "/tmp/in.dat", "-t", "users"},
	}
	for _, sub := range []string{"export", "import"} {
		for _, old := range []string{"--no-col-names", "--no-header"} {
			args := append(append([]string{}, bases[sub]...), old)
			t.Run(sub+" "+old, func(t *testing.T) {
				err := validateOnly(t, sub, args)
				if err == nil || !strings.Contains(err.Error(), "unknown flag: "+old) {
					t.Fatalf("%s must be an unknown flag, got %v", old, err)
				}
			})
		}
		for _, value := range []string{"on", "off"} {
			args := append(append([]string{}, bases[sub]...), "--header", value)
			t.Run(sub+" --header "+value, func(t *testing.T) {
				if err := validateOnly(t, sub, args); err != nil {
					t.Fatalf("--header %s must be legal: %v", value, err)
				}
			})
		}
		t.Run(sub+" --header bogus", func(t *testing.T) {
			args := append(append([]string{}, bases[sub]...), "--header", "bogus")
			err := validateOnly(t, sub, args)
			want := `invalid --header "bogus": must be one of on/off`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want %q, got %v", want, err)
			}
			if !common.IsUsageError(err) {
				t.Errorf("error %q must be a usage error (exit code 2)", err)
			}
		})
	}
}

// TestCLICompressAllFormats pins the single --compress option's contract: the
// same three values are legal for every --format (a file-level frame for DEL/SQL,
// a page codec for Parquet), and an unknown value is a usage error rather than a
// silently uncompressed file. There is no longer a separate parquet-only option.
func TestCLICompressAllFormats(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.dat", "-q", "SELECT 1"}

	for _, format := range []string{"del", "sql", "parquet"} {
		for _, value := range []string{"none", "snappy", "zstd"} {
			args := append(append([]string{}, base...), "-f", format, "--compress", value)
			t.Run("export "+format+" accepts "+value, func(t *testing.T) {
				if err := validateOnly(t, "export", args); err != nil {
					t.Fatalf("--compress %s with -f %s rejected: %v", value, format, err)
				}
			})
		}
	}

	args := append(append([]string{}, base...), "-f", "parquet", "--compress", "gzip")
	err := validateOnly(t, "export", args)
	want := `invalid --compress "gzip": must be one of none/snappy/zstd`
	if err == nil {
		t.Fatalf("expected usage error %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("expected error containing %q, got %q", want, err.Error())
	}
	if !common.IsUsageError(err) {
		t.Errorf("error %q must be a usage error (exit code 2)", err)
	}
}

// TestCLIParquetCompressionFlagRemoved ensures the old parquet-only option is
// gone: passing it is an unknown-flag usage error, not a silent no-op.
func TestCLIParquetCompressionFlagRemoved(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.dat", "-q", "SELECT 1", "-f", "parquet", "--parquet-compression", "zstd"}
	err := validateOnly(t, "export", base)
	if err == nil {
		t.Fatal("--parquet-compression must be an unknown flag after the merge")
	}
	if !strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("expected unknown-flag error, got %q", err.Error())
	}
}

// TestCLIDELFlagRejectedExitCode drives the rejection through the real command
// tree so the exit-2 contract is covered end to end, not just the validator.
func TestCLIDELFlagRejectedExitCode(t *testing.T) {
	*exportCfg = *newExportConfigForTest()
	*importCfg = *newImportConfigForTest()
	resetChangedFlags(exportCmd, importCmd, rootCmd)

	rootCmd.SetArgs([]string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql", "--col-del", "@"})
	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected usage error, got nil")
	}
	if !strings.Contains(err.Error(), "--col-del can only be used with --format del") {
		t.Errorf("unexpected error: %v", err)
	}
	if !common.IsUsageError(err) {
		t.Errorf("error %q must be a usage error (exit code 2)", err)
	}
}

// TestCLILogFormatEnvOverrideRejected covers the IMEX_LOG_FORMAT path: the
// env value goes through the same membership check as the flag, so a typo
// cannot silently fall back to the console layout.
// TestCLIFoldedFlagsAreUnknownUsageErrors pins the user-visible half of the
// 187/188 folds: --no-char-del and --no-escape no longer exist, and passing one
// must be a usage error (exit 2) on both commands with no compatibility alias.
// TestCLIDelimiterParseBoundary checks they are refused at the parse layer; this
// test goes through rootCmd.Execute so the exit-code contract is covered too.
func TestCLIFoldedFlagsAreUnknownUsageErrors(t *testing.T) {
	for _, sub := range []string{"export", "import"} {
		for _, flag := range []string{"--no-char-del", "--no-escape"} {
			*exportCfg = *newExportConfigForTest()
			*importCfg = *newImportConfigForTest()
			resetChangedFlags(exportCmd, importCmd, rootCmd)
			tail := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-f", "del", flag}
			if sub == "export" {
				tail = append(tail, "-o", "/tmp/out.del", "-q", "SELECT 1")
			} else {
				tail = append(tail, "-i", "/tmp/in.del", "-t", "users")
			}
			rootCmd.SetArgs(append([]string{sub}, tail...))
			err := rootCmd.Execute()
			if err == nil {
				t.Errorf("%s %s: expected an unknown-flag error, got nil", sub, flag)
				continue
			}
			if !strings.Contains(err.Error(), "unknown flag: "+flag) {
				t.Errorf("%s %s: error %q must name the unknown flag", sub, flag, err)
			}
			if !common.IsUsageError(err) {
				t.Errorf("%s %s: %q must be a usage error (exit code 2)", sub, flag, err)
			}
		}
	}
}

func TestCLILogFormatEnvOverrideRejected(t *testing.T) {
	t.Setenv("IMEX_LOG_FORMAT", "consoleness")
	*exportCfg = *newExportConfigForTest()
	*importCfg = *newImportConfigForTest()
	logFormat = "console"
	resetChangedFlags(exportCmd, importCmd, rootCmd)

	rootCmd.SetArgs([]string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.del", "-q", "SELECT 1"})
	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected usage error for IMEX_LOG_FORMAT=consoleness, got nil")
	}
	if !strings.Contains(err.Error(), "invalid --log-format") {
		t.Errorf("unexpected error: %v", err)
	}
	if !common.IsUsageError(err) {
		t.Errorf("error %q must be a usage error (exit code 2)", err)
	}
}

// TestCLILogFormatEnvOverridesFlag pins the precedence between --log-format and
// IMEX_LOG_FORMAT: the environment variable wins when both are given, which is
// how every other IMEX_* switch behaves (env is an override, not a default that
// the command line can veto). The flag still works on its own.
func TestCLILogFormatEnvOverridesFlag(t *testing.T) {
	cases := []struct {
		name string
		env  string
		flag string
		want string
	}{
		{"neither given keeps the built-in default", "", "", common.LogFormatConsole},
		{"env only", common.LogFormatText, "", common.LogFormatText},
		{"flag only", "", common.LogFormatText, common.LogFormatText},
		{"both given, env wins", common.LogFormatConsole, common.LogFormatText, common.LogFormatConsole},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("IMEX_LOG_FORMAT", c.env)
			*exportCfg = *newExportConfigForTest()
			*importCfg = *newImportConfigForTest()
			logFormat = common.LogFormatConsole
			common.LogFormat = common.LogFormatConsole
			resetChangedFlags(exportCmd, importCmd, rootCmd)

			args := []string{"export", "-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
				"-o", "/tmp/logfmt-out.del", "-q", "SELECT 1",
				// Deliberately invalid: option validation rejects it before any
				// connection is attempted, so this test never depends on whether a
				// server happens to be listening.
				"--progress-interval", "1ms"}
			if c.flag != "" {
				args = append(args, "--log-format", c.flag)
			}
			rootCmd.SetArgs(args)
			// The run itself is expected to fail; only the resolved layout matters.
			_ = rootCmd.Execute()
			if got := common.LogFormat; got != c.want {
				t.Fatalf("common.LogFormat = %q, want %q", got, c.want)
			}
		})
	}
}

// TestCLIInsertLayout pins the SQL layout defaults: nothing given means one row
// per INSERT (ExtendedInsert false) and --extended-insert opts back into merged
// statements. The old --single-row-insert spelling is gone (see the CLI matrix),
// so giving it must not silently fall back to the default layout.
func TestCLIInsertLayout(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql"}

	if err := validateOnly(t, "export", base); err != nil {
		t.Fatalf("default layout: %v", err)
	}
	if exportCfg.ExtendedInsert {
		t.Error("default ExtendedInsert = true, one row per INSERT must be the default")
	}

	if err := validateOnly(t, "export", append(append([]string{}, base...), "--extended-insert")); err != nil {
		t.Fatalf("--extended-insert: %v", err)
	}
	if !exportCfg.ExtendedInsert {
		t.Error("--extended-insert did not reach the config")
	}
}

// TestCLIProgressInterval pins the cadence option: absent flag keeps the
// shipped 5 s default on both subcommands, a value at or above the floor reaches
// the config verbatim, and anything else is a usage error. Two floors are pinned
// here: a non-positive value, which would panic time.NewTicker (0 is not a
// second way to spell "no progress" — no option switches the heartbeat off, so
// it stays a usage error), and config.MinProgressInterval, because an
// interval shorter than a batch turns the heartbeat into a per-batch line — a
// 200,000-row import runs 200 batches in ~1.4 s (~7 ms each), and at 1ns a
// 10-row, 4 ms import wrote 780 records and 132 KB of log.
func TestCLIProgressInterval(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb"}
	exportArgs := append(append([]string{}, base...), "-o", "/tmp/out.del", "-q", "SELECT 1")
	importArgs := append(append([]string{}, base...), "-i", "/tmp/in.del", "-t", "users")

	if err := validateOnly(t, "export", exportArgs); err != nil {
		t.Fatalf("export without --progress-interval: %v", err)
	}
	if exportCfg.ProgressInterval != config.DefaultProgressInterval {
		t.Errorf("export default = %v, want %v", exportCfg.ProgressInterval, config.DefaultProgressInterval)
	}
	if err := validateOnly(t, "import", importArgs); err != nil {
		t.Fatalf("import without --progress-interval: %v", err)
	}
	if importCfg.ProgressInterval != config.DefaultProgressInterval {
		t.Errorf("import default = %v, want %v", importCfg.ProgressInterval, config.DefaultProgressInterval)
	}

	for _, tc := range []struct {
		value   string
		want    time.Duration
		wantErr string
	}{
		{value: "100ms", want: 100 * time.Millisecond},
		{value: "30s", want: 30 * time.Second},
		{value: "10ms", wantErr: "invalid --progress-interval"},
		{value: "1ms", wantErr: "invalid --progress-interval"},
		{value: "0", wantErr: "invalid --progress-interval"},
		{value: "-1s", wantErr: "invalid --progress-interval"},
	} {
		flag := "--progress-interval=" + tc.value
		for _, sub := range []string{"export", "import"} {
			args := exportArgs
			if sub == "import" {
				args = importArgs
			}
			err := validateOnly(t, sub, append(append([]string{}, args...), flag))
			if tc.wantErr != "" {
				if err == nil {
					t.Errorf("%s %s: expected usage error, got nil", sub, flag)
					continue
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("%s %s: error %q lacks %q", sub, flag, err, tc.wantErr)
				}
				if !common.IsUsageError(err) {
					t.Errorf("%s %s: %q must be a usage error (exit code 2)", sub, flag, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s %s: unexpected error %v", sub, flag, err)
				continue
			}
			got := exportCfg.ProgressInterval
			if sub == "import" {
				got = importCfg.ProgressInterval
			}
			if got != tc.want {
				t.Errorf("%s %s: ProgressInterval = %v, want %v", sub, flag, got, tc.want)
			}
		}
	}
}

// TestCLIImportStatementSize pins the deliberate asymmetry of one flag name on
// two subcommands. On export --statement-size is the merged-statement budget, so
// it has a non-zero default and 0 is nonsense. On import it is an optional cap
// over the server-derived byte budget, so 0 is the documented "no extra cap" and
// must parse. Both sides still share the same upper bound.
func TestCLIImportStatementSize(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb"}
	importArgs := append(append([]string{}, base...), "-i", "/tmp/in.del", "-t", "users")
	exportArgs := append(append([]string{}, base...), "-o", "/tmp/out.sql", "-q", "SELECT 1", "-f", "sql")

	if err := validateOnly(t, "import", importArgs); err != nil {
		t.Fatalf("import without --statement-size: %v", err)
	}
	if importCfg.StatementSize != 0 {
		t.Errorf("import default --statement-size = %d, want 0 (no extra cap)", importCfg.StatementSize)
	}

	for _, tc := range []struct {
		value   string
		want    int
		wantErr string
	}{
		{value: "0", want: 0},
		{value: "1", want: 1},
		{value: "65536", want: 65536},
		{value: "268435456", want: 268435456},
		{value: "268435457", wantErr: "invalid --statement-size"},
		{value: "-1", wantErr: "invalid --statement-size"},
	} {
		flag := "--statement-size=" + tc.value
		err := validateOnly(t, "import", append(append([]string{}, importArgs...), flag))
		if tc.wantErr != "" {
			if err == nil {
				t.Errorf("import %s: expected usage error, got nil", flag)
				continue
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("import %s: error %q lacks %q", flag, err, tc.wantErr)
			}
			if !common.IsUsageError(err) {
				t.Errorf("import %s: %q must be a usage error (exit code 2)", flag, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("import %s: unexpected error %v", flag, err)
			continue
		}
		if importCfg.StatementSize != tc.want {
			t.Errorf("import %s: StatementSize = %d, want %d", flag, importCfg.StatementSize, tc.want)
		}
	}

	// Export keeps rejecting 0: there the value is a budget that must exist, not
	// the absence of one.
	err := validateOnly(t, "export", append(append([]string{}, exportArgs...), "--statement-size=0"))
	if err == nil {
		t.Fatal("export --statement-size=0 must stay a usage error")
	}
	if !strings.Contains(err.Error(), "--statement-size") {
		t.Errorf("unexpected error: %v", err)
	}
	if !common.IsUsageError(err) {
		t.Errorf("export --statement-size=0: %q must be a usage error (exit code 2)", err)
	}
}

// TestCLIEncryptArgsCountIsUsageError pins the positional-argument check of the
// encrypt subcommand to the exit-code contract: a wrong argument count is a
// usage problem (exit code 2), the same as every rejected option. cobra's own
// ExactArgs returns a plain error, which main.go would map to exit code 1.
func TestCLIEncryptArgsCountIsUsageError(t *testing.T) {
	*exportCfg = *newExportConfigForTest()
	*importCfg = *newImportConfigForTest()
	logFormat = "console"
	resetChangedFlags(exportCmd, importCmd, rootCmd)
	defer resetChangedFlags(exportCmd, importCmd, rootCmd)

	for _, tc := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"missing password", []string{"encrypt"}, "encrypt accepts 1 argument(s), received 0"},
		{"extra password", []string{"encrypt", "a", "b"}, "encrypt accepts 1 argument(s), received 2"},
	} {
		rootCmd.SetArgs(tc.args)
		err := rootCmd.Execute()
		if err == nil {
			t.Fatalf("%s: expected usage error, got nil", tc.name)
		}
		if !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
		if !common.IsUsageError(err) {
			t.Errorf("%s: error %q must be a usage error (exit code 2)", tc.name, err)
		}
	}

	// A correct call must still pass the args check and reach RunE; with no key
	// set it fails as a runtime error, not as a usage error.
	t.Setenv("IMEX_KEY", "")
	rootCmd.SetArgs([]string{"encrypt", "secret"})
	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("encrypt with empty IMEX_KEY should fail")
	}
	if common.IsUsageError(err) {
		t.Errorf("missing key is a runtime failure, not a usage error: %v", err)
	}
	if !strings.Contains(err.Error(), "IMEX_KEY") {
		t.Errorf("unexpected error: %v", err)
	}
}

// newExportConfigForTest creates a fresh ExportConfig with defaults.
func newExportConfigForTest() *config.ExportConfig {
	return config.NewExportConfig()
}

// resetChangedFlags clears the "was this flag set on the command line" marker of
// every flag that a previous case touched.
func resetChangedFlags(cmds ...*cobra.Command) {
	for _, c := range cmds {
		clear := func(f *pflag.Flag) { f.Changed = false }
		c.Flags().VisitAll(clear)
		c.PersistentFlags().VisitAll(clear)
	}
}

// newImportConfigForTest creates a fresh ImportConfig with defaults.
func newImportConfigForTest() *config.ImportConfig {
	return config.NewImportConfig()
}

// TestCLIParallelExportRejectsPipelineOptions pins the contract the parallel
// export path now has: the two hand-off options belong to the single-threaded
// pipeline, so a run that asks for both at once is refused as a usage error
// instead of accepting values nothing reads and logging that it ignored them.
//
// "Explicitly passed" is what decides, not the value: --batch-size 1000 together
// with --threads 4 is refused too, because the user did ask for the option and
// the answer is that the sharded path cannot honour it whatever the number is.
func TestCLIParallelExportRejectsPipelineOptions(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.del", "-q", "SELECT 1"}
	with := func(extra ...string) []string {
		return append(append([]string{}, base...), extra...)
	}

	cases := []struct {
		name      string
		args      []string
		wantErr   bool
		errSubstr string
	}{
		{"threads alone is accepted", with("--threads", "4"), false, ""},
		{"threads with batch-size", with("--threads", "4", "--batch-size", "50000"), true, "--batch-size"},
		{"threads with pipeline-buffer", with("--threads", "4", "--pipeline-buffer", "32"), true, "--pipeline-buffer"},
		{
			// The flag is refused at its own default: what matters is that it was
			// passed, not which value came with it.
			name: "threads with batch-size at the default", args: with("--threads", "4", "--batch-size", "1000"),
			wantErr: true, errSubstr: "--batch-size",
		},
		{"threads 1 with batch-size", with("--threads", "1", "--batch-size", "50000"), false, ""},
		{"batch-size without threads", with("--batch-size", "50000"), false, ""},
		{
			name:      "invalid threads is still reported first",
			args:      with("--threads", "0", "--batch-size", "50000"),
			wantErr:   true,
			errSubstr: "invalid --threads",
		},
		{
			name:      "invalid batch-size is reported before the conflict",
			args:      with("--threads", "4", "--batch-size", "0"),
			wantErr:   true,
			errSubstr: "invalid --batch-size",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOnly(t, "export", tc.args)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("validateOnly: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error containing %q, got nil", tc.errSubstr)
			}
			if !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("error = %q, want it to contain %q", err, tc.errSubstr)
			}
			if !common.IsUsageError(err) {
				t.Errorf("a refused option combination must be a usage error (exit 2), got %v", err)
			}
		})
	}
}

// TestCLINoMergeValidation pins the combinations --no-merge accepts: it is a
// parallel DEL/SQL mode, so one thread has nothing to split and Parquet shards
// cannot be concatenated into one container.
func TestCLINoMergeValidation(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-o", "/tmp/out.del", "-q", "SELECT 1"}
	with := func(extra ...string) []string {
		return append(append([]string{}, base...), extra...)
	}

	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"threads>1 DEL accepted", with("--threads", "4", "--no-merge"), ""},
		{"threads>1 SQL accepted", with("--threads", "4", "--no-merge", "-f", "sql"), ""},
		{"threads 1 refused", with("--no-merge"), "--no-merge requires --threads > 1"},
		{"parquet refused", with("--threads", "4", "--no-merge", "-f", "parquet"), "--no-merge cannot be used with --format parquet"},
		{"parquet refused before threads check", with("--no-merge", "-f", "parquet"), "--no-merge cannot be used with --format parquet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOnly(t, "export", tc.args)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateOnly: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tc.wantErr)
			}
			if !common.IsUsageError(err) {
				t.Errorf("a refused option combination must be a usage error (exit 2), got %v", err)
			}
		})
	}
}

// TestCLIImportKeepsPipelineOptionsWithThreads is the other half of the same
// rule: the parallel importer really does read both options — its reader hands
// batches to N writers through a queue of --pipeline-buffer depth — so nothing
// there may be rejected.
func TestCLIImportKeepsPipelineOptionsWithThreads(t *testing.T) {
	args := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb",
		"-i", "/tmp/in.del", "-t", "users",
		"--threads", "4", "--batch-size", "50000", "--pipeline-buffer", "32"}

	if err := validateOnly(t, "import", args); err != nil {
		t.Fatalf("import with all three options: %v", err)
	}
	if importCfg.BatchSize != 50000 || importCfg.PipelineBuffer != 32 || importCfg.ImportThreads != 4 {
		t.Errorf("config lost a value: batch=%d buffer=%d threads=%d",
			importCfg.BatchSize, importCfg.PipelineBuffer, importCfg.ImportThreads)
	}
}

// TestDispatchParentExplainsConnectionShorthands pins the one-sentence hint
// attached to "unknown shorthand flag" on the list/show parents. Those commands
// own no connection flags, so -h/-u/-p/-P given without an object subcommand
// used to fail with a bare pflag message that blamed the wrong letter ("-hxx"
// reported 'x', because on the parent -h is Cobra's bool help flag). Now the
// parents accept only --help, so -h is rejected by name instead. Leaves and
// non-dispatch commands must keep their own messages untouched. The hint must
// enumerate the parent's valid objects, in registry order.
func TestDispatchParentExplainsConnectionShorthands(t *testing.T) {
	const hint = "needs an object subcommand"
	// The command tree is package-level and flag values survive Execute(). The
	// long --help flag is a bool whose value stays true after one case, and
	// resetChangedFlags only clears Changed, so later tests would print help
	// instead of running the command. Restore every flag to its default value
	// between cases and on the way out.
	resetFlagState := func() {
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
	defer resetFlagState()

	cases := []struct {
		name     string
		args     []string
		wantHint bool
	}{
		{"list -hxx", []string{"list", "-hxx"}, true},
		{"list -uxx", []string{"list", "-uxx"}, true},
		{"list -pxx", []string{"list", "-pxx"}, true},
		{"list -Px", []string{"list", "-Px"}, true},
		{"list --help mixed with connection flags", []string{"list", "--help", "-hxx", "-uxx", "-pxx", "-Px"}, true},
		{"show -uxx", []string{"show", "-uxx"}, true},
		{"show -Px", []string{"show", "-Px"}, true},
		{"list tables -hxx is a leaf", []string{"list", "tables", "-hxx"}, false},
		{"show tab -hxx is a leaf", []string{"show", "tab", "-hxx"}, false},
		{"root -?", []string{"-?"}, false},
		{"version -hxx", []string{"version", "-hxx"}, false},
		{"encrypt -hxx", []string{"encrypt", "-hxx"}, false},
		{"export -S", []string{"export", "-S"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlagState()
			rootCmd.SetArgs(tc.args)
			err := rootCmd.Execute()
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.wantHint && !common.IsUsageError(err) {
				t.Errorf("expected a UsageError (exit 2), got %T: %v", err, err)
			}
			if got := strings.Contains(err.Error(), hint); got != tc.wantHint {
				t.Errorf("hint present = %v, want %v; error = %q", got, tc.wantHint, err.Error())
			}
			if tc.wantHint {
				// -h is now rejected by name; other unknown shorthands keep
				// pflag's original wording before the hint.
				if !strings.Contains(err.Error(), "unknown shorthand flag") &&
					!strings.Contains(err.Error(), "-h is not defined") {
					t.Errorf("original pflag message must be preserved, got %q", err.Error())
				}
			}
		})
	}

	// The hint must stay one sentence and spell out the concrete objects, not a
	// placeholder. Both parents reuse the same order as their bare-command
	// "needs an object subcommand" error, which comes from this same function.
	checks := []struct {
		args []string
		want string
	}{
		{[]string{"list", "-hxx"}, `-h is not defined on imex list (use --help for help); imex list needs an object subcommand: databases, schemas, tables, views, columns, indexes, triggers, procedures, functions, events, outlines`},
		{[]string{"show", "-uxx"}, `unknown shorthand flag: 'u' in -uxx; imex show needs an object subcommand: schema, table, view, trigger, event, procedure, function, outline`},
	}
	for _, ck := range checks {
		resetFlagState()
		rootCmd.SetArgs(ck.args)
		err := rootCmd.Execute()
		if err == nil {
			t.Fatalf("expected an error for %v", ck.args)
		}
		if err.Error() != ck.want {
			t.Errorf("unexpected error for %v:\n got %q\nwant %q", ck.args, err.Error(), ck.want)
		}
		// One separator means exactly one appended clause, i.e. a single sentence.
		if n := strings.Count(err.Error(), "; "); n != 1 {
			t.Errorf("hint must append exactly one clause, got %d separators: %q", n, err.Error())
		}
		// A placeholder would defeat the point: the objects must be enumerated.
		if strings.Contains(err.Error(), "<object>") {
			t.Errorf("hint must list concrete objects, got %q", err.Error())
		}
	}
}

// TestLogFlagsShareOneLayer pins the layer merge: --log-level used to be a
// per-command flag while --log-format was a root persistent one, so they sat in
// different help sections. Both are declared by registerConnFlags now.
func TestLogFlagsShareOneLayer(t *testing.T) {
	if f := rootCmd.PersistentFlags().Lookup("log-format"); f != nil {
		t.Errorf("--log-format is still a root persistent flag")
	}
	for _, path := range [][]string{{"export"}, {"import"}, {"list", "tab"}, {"show", "tab"}, {"exec"}} {
		cmd, _, err := rootCmd.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		name := strings.Join(path, " ")
		if cmd.Flags().Lookup("log-level") == nil || cmd.Flags().Lookup("log-format") == nil {
			t.Errorf("%s: both log flags must be local", name)
		}
		if cmd.InheritedFlags().Lookup("log-level") != nil || cmd.InheritedFlags().Lookup("log-format") != nil {
			t.Errorf("%s: a log flag is still inherited", name)
		}
	}
}

// TestHeaderRegisteredOnEveryResultCommand pins the uniform --header surface:
// export/import (DEL file), list/exec (result table) and show (a definition,
// which has no header row) all accept it, and the old spelling is gone.
func TestHeaderRegisteredOnEveryResultCommand(t *testing.T) {
	for _, path := range [][]string{
		{"export"}, {"import"}, {"list", "tab"}, {"show", "tab"}, {"exec"},
	} {
		cmd, _, err := rootCmd.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		name := strings.Join(path, " ")
		f := cmd.Flags().Lookup("header")
		if f == nil {
			t.Errorf("%s: --header missing", name)
		} else if f.DefValue != "on" {
			t.Errorf("%s: --header default = %q, want on", name, f.DefValue)
		}
		if cmd.Flags().Lookup("no-col-names") != nil {
			t.Errorf("%s: --no-col-names must be gone", name)
		}
	}
}

// TestSnapshotConsistencyFlagFace pins the read-consistency option's CLI face:
// export carries it, it is a bool with no shorthand, its default is false — so a
// run that says nothing sends no isolation statement on any read connection —
// and no other command carries it. The option is deliberately CLI-only: contract
// face ④ keeps its six IMEX_* names, so a run cannot inherit this decision from
// the environment and an operator reading a log line sees the choice the command
// made.
func TestSnapshotConsistencyFlagFace(t *testing.T) {
	f := exportCmd.Flags().Lookup("snapshot-consistency")
	if f == nil {
		t.Fatal("export has no --snapshot-consistency")
	}
	if f.Value.Type() != "bool" {
		t.Errorf("--snapshot-consistency type = %q, want bool", f.Value.Type())
	}
	if f.DefValue != "false" {
		t.Errorf("--snapshot-consistency default = %q, want false", f.DefValue)
	}
	if f.Shorthand != "" {
		t.Errorf("--snapshot-consistency has shorthand %q, want none", f.Shorthand)
	}
	for _, c := range []*cobra.Command{importCmd} {
		if c.Flags().Lookup("snapshot-consistency") != nil {
			t.Errorf("%s carries --snapshot-consistency, which only the export read path can honour", c.Name())
		}
	}
	for _, parent := range []*cobra.Command{newListCmd(), newShowCmd()} {
		for _, sub := range parent.Commands() {
			if sub.Flags().Lookup("snapshot-consistency") != nil {
				t.Errorf("%s %s carries --snapshot-consistency", parent.Name(), sub.Name())
			}
		}
	}
	for _, s := range connEnvSources {
		if s.env == "IMEX_SNAPSHOT_CONSISTENCY" {
			t.Fatalf("contract face ④ grew an environment source for --snapshot-consistency: %+v", connEnvSources)
		}
	}
	if len(connEnvSources) != 6 {
		t.Errorf("connection environment sources = %d, want 6: %+v", len(connEnvSources), connEnvSources)
	}
}

// TestSnapshotConsistencyValueReachesConfig pins the wiring between the flag and
// the exporter's decision: parsing the flag sets the config field the two read
// paths consult, and leaving it out clears it again.
func TestSnapshotConsistencyValueReachesConfig(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{}, false},
		{[]string{"--snapshot-consistency"}, true},
		{[]string{"--snapshot-consistency=true"}, true},
		{[]string{"--snapshot-consistency=false"}, false},
	} {
		// The command tree is package-level and flag values survive a Parse, so
		// each case starts from the documented default rather than whatever the
		// previous case left behind.
		exportCfg.SnapshotConsistency = false
		resetChangedFlags(exportCmd, importCmd, rootCmd)
		if err := exportCmd.Flags().Parse(tc.args); err != nil {
			t.Fatalf("parse %v: %v", tc.args, err)
		}
		if exportCfg.SnapshotConsistency != tc.want {
			t.Errorf("%v sets SnapshotConsistency = %v, want %v", tc.args, exportCfg.SnapshotConsistency, tc.want)
		}
	}
}
