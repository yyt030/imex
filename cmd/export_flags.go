package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/imex/internal/config"
)

// exportDefaultCharset is a temp variable for the --default-charset flag.
// The struct field exportCfg.DefaultCharset already has "utf8mb4" from NewExportConfig().
// We use "" as the flag default so cobra doesn't show "(default ...)" in help.
// In RunE, if this is non-empty, we override the struct field.
var exportDefaultCharset string

// exportCompress is the temp variable for --compress. "" means the flag was not
// given, so RunE may fall back to IMEX_COMPRESS and finally to "none"; this
// mirrors exportDefaultCharset and keeps "explicit flag wins" true.
var exportCompress string

// registerExportFlags registers all flags for the export subcommand.
// Descriptions and defaults follow docs/cli-oracle.txt apart from the
// deltas registered in that file's header.
func registerExportFlags(cmd *cobra.Command) {
	f := cmd.Flags()

	registerConnFlags(f, &exportCfg.Config, connFlagOpts{
		HelpLabel:         "help for export",
		DatabaseUsage:     "Database name (also IMEX_DATABASE)",
		CharsetTarget:     &exportDefaultCharset,
		CharsetDefault:    "",
		CharsetUsage:      "Connection & output-file charset (utf8mb4 default)",
		MessagesUsage:     "Redirect the command log to this file; with it, nothing is printed to stderr",
		OutputTarget:      &exportCfg.Output,
		NoOverwriteTarget: &exportCfg.NoOverwrite,
		OutputUsage:       "Output file path (required)",
	})

	// Progress cadence
	f.DurationVar(&exportCfg.ProgressInterval, "progress-interval", config.DefaultProgressInterval,
		"Periodic progress log interval (min 100ms)")

	// Session variables (repeatable)
	f.StringArrayVar(&exportCfg.SessionVars, "session-var", nil,
		"Set a session variable (repeatable), e.g. sql_mode=STRICT_TRANS_TABLES")

	// Export-specific options
	f.StringVarP(&exportCfg.Format, "format", "f", "del",
		"Output file format ("+enumNames(config.Formats())+")")
	f.StringVar(&exportCompress, "compress", "",
		"Compress DEL/SQL output ("+enumNames(config.Compressions())+", default none; also IMEX_COMPRESS; not with parquet)")
	f.StringVarP(&exportCfg.Query, "query", "q", "", "SQL SELECT statement, or @file to read it from a file")

	// DEL format modifiers
	f.StringVar(&exportCfg.DelModifier.CharDel, "char-del", "\"",
		"String delimiter; empty disables it")
	f.StringVar(&exportCfg.DelModifier.ColDel, "col-del", ",", "Column delimiter")
	f.StringVar(&exportCfg.DelModifier.RowDel, "row-del", "\n", "Row delimiter")
	f.StringVar(&exportCfg.DelModifier.Escape, "escape", "\"",
		"Escape character; empty disables it")
	f.StringVar(&exportCfg.DelModifier.TimestampFmt, "timestamp-fmt", "yyyy-MM-dd HH:mm:ss", "Timestamp format")
	f.StringVar(&exportCfg.DelModifier.DateFmt, "date-fmt", "yyyy-MM-dd", "Date format")
	f.StringVar(&exportCfg.DelModifier.Header, "header", string(config.HeaderOn),
		"Include the header row (on/off)")

	// SQL format modifiers
	f.IntVar(&exportCfg.StatementSize, "statement-size", config.DefaultStatementSize, "Max bytes per merged INSERT")
	f.BoolVar(&exportCfg.ExtendedInsert, "extended-insert", false, "Merge rows into multi-row INSERTs")
	f.StringVar(&exportCfg.SQLDialect, "sql-dialect", string(config.SQLDialectAuto),
		"SQL dump grammar ("+enumNames(config.SQLDialects())+")")

	// Parquet format modifiers
	f.StringVar(&exportCfg.ParquetCompression, "parquet-compression", config.ParquetCompressionNone,
		"Compression: "+strings.Join(config.ParquetCompressions(), ", "))

	// Binary column encoding: one three-way choice replaces the old mutually
	// exclusive --hex-blob / --no-hex-blob boolean pair. The value list comes
	// from the same registry the validator and the invalid-value error read.
	f.StringVar(&exportCfg.BlobEncoding, "blob-encoding", string(config.BlobEncodingAuto),
		"Binary encoding ("+enumNames(config.BlobEncodings())+")")

	// Pipeline hand-off controls. Both are read only by the single-threaded path;
	// a parallel shard sizes its look-ahead from --shard-buffer-mb divided
	// across shards, so exportParallel reports when these were moved.
	f.IntVar(&exportCfg.BatchSize, "batch-size", config.DefaultBatchSize, "Rows per hand-off batch; with --threads>1 it is a usage error")
	f.IntVar(&exportCfg.PipelineBuffer, "pipeline-buffer", config.DefaultPipelineBuffer, "Hand-off queue depth in batches; --threads>1 is a usage error")

	// Parallel export
	f.IntVar(&exportCfg.Threads, "threads", 1, "Number of parallel export workers (1 = no parallelism); range count is decided by data volume and --shard-rows, not by this value")
	f.StringVar(&exportCfg.ShardKey, "shard-key", "", "Column used to shard a parallel export; defaults to the primary key")
	f.IntVar(&exportCfg.ShardBufferMB, "shard-buffer-mb", config.DefaultShardBufferMB,
		"Total look-ahead buffer in MiB shared by parallel export shards (1 = minimum; only used with --threads>1)")
	f.Int64Var(&exportCfg.ShardRows, "shard-rows", config.DefaultShardRows,
		"Target rows per shard of a parallel export (the probe step); range count = ceil(EXPLAIN estimate / this value), capped by --max-shard-ranges (0 = use default; only used with --threads>1)")
	f.IntVar(&exportCfg.MaxShardRanges, "max-shard-ranges", config.DefaultMaxShardRanges,
		"Hard cap on the number of parallel export ranges; when hit, the step is recomputed from the cap to keep shards balanced (only used with --threads>1)")

	// Deprecated alias: --min-parallel-rows was renamed to --shard-rows because
	// the value is the per-shard step, not a minimum. Both write through to the
	// same field; the alias is hidden from help and prints a deprecation warning.
	f.Int64Var(&exportCfg.ShardRows, "min-parallel-rows", config.DefaultShardRows,
		"Deprecated alias for --shard-rows")
	_ = f.MarkDeprecated("min-parallel-rows", "use --shard-rows instead")

	// Read consistency. Off by default: the read is one statement, and the server
	// fixes that statement's snapshot at its start, so the extra statements bought
	// nothing while leaving a read transaction open for the whole run.
	f.BoolVar(&exportCfg.SnapshotConsistency, "snapshot-consistency", false,
		"Open a consistent snapshot on each read connection before the query")

	// Append each format-scoped option's scope to its own help text, from the
	// registry cmd/validate.go rejects with.
	annotateOptionScopes(cmd, config.ExportOptionScopes())
}
