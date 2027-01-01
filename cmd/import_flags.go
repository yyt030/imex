package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/imex/internal/config"
)

// importDefaultCharset is a temp variable for the --default-charset flag.
// See exportDefaultCharset for rationale.
var importDefaultCharset string

// importCompress is the temp variable for --compress. "" means "auto": infer
// from a .zst suffix; an explicit value wins over the suffix. No env override.
var importCompress string

// registerImportFlags registers all flags for the import subcommand.
// Descriptions and defaults follow docs/cli-oracle.txt apart from the
// deltas registered in that file's header.
func registerImportFlags(cmd *cobra.Command) {
	f := cmd.Flags()

	registerConnFlags(f, &importCfg.Config, connFlagOpts{
		HelpLabel:      "help for import",
		DatabaseUsage:  "Database name (also IMEX_DATABASE)",
		CharsetTarget:  &importDefaultCharset,
		CharsetDefault: "",
		CharsetUsage:   "Connection & input-file charset (utf8mb4 default)",
		MessagesUsage:  "Redirect the command log to this file; with it, nothing is printed to stderr",
	})

	// Progress cadence
	f.DurationVar(&importCfg.ProgressInterval, "progress-interval", config.DefaultProgressInterval,
		"Periodic progress log interval (min 100ms)")

	// Session variables (repeatable)
	f.StringArrayVar(&importCfg.SessionVars, "session-var", nil,
		"Set a session variable (repeatable), e.g. sql_mode=STRICT_TRANS_TABLES")

	// Import-specific options
	f.StringVarP(&importCfg.Input, "input", "i", "", "Input file path (required)")
	f.StringVarP(&importCfg.Format, "format", "f", "del",
		"Input file format ("+enumNames(config.Formats())+")")
	f.StringVar(&importCompress, "compress", "",
		"Compression ("+enumNames(config.Compressions())+"; default auto from .zst/.snz suffix): decompress a DEL/SQL file frame; ignored for Parquet")
	f.StringVarP((*string)(&importCfg.Mode), "mode", "M", "insert",
		strings.Join(config.ImportModes(), ", ")+" (MySQL: REPLACE INTO)")
	f.StringVarP(&importCfg.Table, "table", "t", "", "Target table name")
	f.StringVarP(&importCfg.Columns, "columns", "c", "", "Target columns (one per input column) or file=table mapping (subset ok)")

	// DEL format modifiers
	f.StringVar(&importCfg.DelModifier.CharDel, "char-del", "\"",
		"String delimiter; empty disables it")
	f.StringVar(&importCfg.DelModifier.ColDel, "col-del", ",", "Column delimiter")
	f.StringVar(&importCfg.DelModifier.RowDel, "row-del", "\n", "Row delimiter")
	f.StringVar(&importCfg.DelModifier.Escape, "escape", "\"",
		"Escape character; empty disables it")
	f.StringVar(&importCfg.DelModifier.TimestampFmt, "timestamp-fmt", "yyyy-MM-dd HH:mm:ss", "Timestamp format")
	f.StringVar(&importCfg.DelModifier.DateFmt, "date-fmt", "yyyy-MM-dd", "Date format")
	f.StringVar(&importCfg.DelModifier.Header, "header", string(config.HeaderOn),
		"Include the header row (on/off)")

	// Import-specific DEL options
	f.IntVar(&importCfg.SkipCount, "skip-count", 0, "Skip first n data rows (header is consumed separately)")
	f.IntVar(&importCfg.RowCount, "row-count", 0, "Import at most n rows (0=unlimited)")
	f.IntVar(&importCfg.CommitCount, "commit-count", 1000, "Commit every n rows")

	// Pipeline hand-off controls
	f.IntVar(&importCfg.BatchSize, "batch-size", config.DefaultBatchSize, "Rows per INSERT batch")
	f.IntVar(&importCfg.PipelineBuffer, "pipeline-buffer", config.DefaultPipelineBuffer, "Hand-off queue depth in batches (0 = synchronous)")
	f.IntVar(&importCfg.StatementSize, "statement-size", 0, "Byte ceiling per generated INSERT (0 = server packet budget)")

	// Parallel import
	f.IntVar(&importCfg.ImportThreads, "threads", 1, "Number of parallel import tasks (1 = no parallelism)")

	// Append each format-scoped option's scope to its own help text, from the
	// registry cmd/validate.go rejects with.
	annotateOptionScopes(cmd, config.ImportOptionScopes())
}
