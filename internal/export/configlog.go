package export

import (
	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// effectiveHexBlob resolves the binary-column encoding for a run:
// --blob-encoding hex forces it on, raw forces it off, and auto (the default,
// also an empty value from a caller building ExportConfig by hand) asks the
// engine whether hex is mandatory and otherwise lets the charset decide.
//
// The single-threaded path, a parallel shard, and the configuration record all
// need the same answer, so it lives in one place here.
//
// Which engines must always go out as 0x hex is the backend's fact to own (see
// HexBlobMandatory), not a name this package compares: --engine pg is always on,
// because a PostgreSQL server rejects a NUL in any text value (measured:
// `ERROR: invalid byte sequence for encoding "UTF8": 0x00`, SQLSTATE 22021, on
// the first row of a bytea column dumped raw under utf8mb4) and the charset rule
// that exists to protect MySQL's byte-safe charsets cannot apply to bytea.
// --blob-encoding raw is refused for that engine in cmd/engine.go rather than
// silently overridden.
func effectiveHexBlob(cfg *config.ExportConfig) bool {
	switch config.BlobEncoding(cfg.BlobEncoding) {
	case config.BlobEncodingHex:
		return true
	case config.BlobEncodingRaw:
		return false
	}
	if backend.Lookup(cfg.Engine).HexBlobMandatory() {
		return true
	}
	return config.HexBlobForCharset(cfg.DefaultCharset)
}

// resolveSQLDialect answers one question: which grammar does a -f sql dump get
// written in. An explicit --sql-dialect wins; auto follows the grammar of the
// engine the run talks to, which the caller passes in as the backend's own answer
// (a library caller may leave cfg.Engine unset while naming a backend). Both the
// writer and the binary-encoding rule read it here so they cannot drift apart.
func resolveSQLDialect(cfg *config.ExportConfig, engine string) config.SQLDialect {
	switch config.SQLDialect(cfg.SQLDialect) {
	case config.SQLDialectPG, config.SQLDialectDM, config.SQLDialectMySQL:
		return config.SQLDialect(cfg.SQLDialect)
	default: // auto — follow the connected engine's own grammar
		return config.NativeDialect(engine)
	}
}

// dialectEngine is the auto answer for a caller that only has the config: the
// recorded engine, folded through the same normalisation the backend lookup uses,
// so --engine PG and --engine "  Pg  " get the pg grammar as they do when a
// backend is connected.
func dialectEngine(cfg *config.ExportConfig) string {
	return string(backend.Normalize(cfg.Engine))
}

// sqlBinaryHex reports whether a -f sql dump has to write binary columns as the
// dialect's hex literal. effectiveHexBlob answers for the source side, and pg and
// dm add a target-side constraint the source cannot waive: neither grammar carries
// a raw byte inside a text literal, so a dump that writes the stored bytes
// verbatim does not load at all. Measured on PostgreSQL 14.24 with a MySQL BLOB
// source and --sql-dialect pg: `ERROR: invalid byte sequence for encoding "UTF8":
// 0xbe` on the first row; the dm grammar cannot represent the bytes either, which
// is why its own literal is HEXTORAW('..').
func sqlBinaryHex(cfg *config.ExportConfig, engine string, hex bool) bool {
	if hex {
		return true
	}
	switch resolveSQLDialect(cfg, engine) {
	case config.SQLDialectPG, config.SQLDialectDM:
		return true
	}
	return false
}

// logExportConfig writes the one record that says what the run is about to do.
//
// It is filtered by --format through the same registry cmd/validate.go rejects
// with (config.ExportOptionScopes), so a field appears exactly when the chosen
// format reads it: a --format sql run no longer prints the DEL delimiters it
// ignored, and a --format del run no longer prints --statement-size, which only
// the SQL writer bounds. Because the rejection check runs first, the fields left
// here are the ones whose value the operator actually chose.
//
// One record per command is the contract the --messages file layout depends on.
func logExportConfig(cfg *config.ExportConfig) {
	common.Logger.Info("export config", exportConfigFields(cfg)...)
}

// exportConfigFields resolves the record's key/value pairs, in reading order:
// connection, input and output, parallelism and hand-off, charset, the format's
// own layout, logging. Splitting it out of the log call keeps the format filter
// assertable without a logger.
func exportConfigFields(cfg *config.ExportConfig) []interface{} {
	hex := effectiveHexBlob(cfg)
	if cfg.Format == "sql" {
		// A SQL dump answers to the dialect too, so the record reports what that
		// writer will actually do rather than what the source engine alone implies.
		hex = sqlBinaryHex(cfg, dialectEngine(cfg), hex)
	}

	fields := []struct {
		flag  string // the command-line option this field reports
		key   string
		value interface{}
	}{
		// Connection
		{"engine", "engine", cfg.Engine},
		{"host", "host", cfg.Host},
		{"port", "port", cfg.Port},
		{"user", "user", cfg.User},
		{"database", "database", cfg.Database},

		// Input and output
		{"output", "output", cfg.Output},
		{"format", "format", cfg.Format},
		// File-level compression on the DEL/SQL stream. none means the dump is
		// written verbatim; the scope registry hides this field for parquet,
		// whose codec is reported by parquet_compression below instead.
		{"compress", "compress", cfg.Compress},
		// -q may span lines. Fold layout whitespace so the one-per-run config
		// record stays on one readable line; the statement the exporter sends is
		// the untouched cfg.Query, this is display only.
		{"query", "query", common.NormalizeSQLWhitespace(cfg.Query)},
		// query_file is only meaningful when "-q @file" was the source of the
		// query; an inline -q leaves it empty and prints nothing, so the record
		// keeps naming where the SQL came from.
		{"query-file", "query_file", cfg.QueryFile},
		{"no-overwrite", "no_overwrite", cfg.NoOverwrite},

		// Parallelism and hand-off
		{"threads", "threads", cfg.Threads},
		{"shard-key", "shard_key", cfg.ShardKey},
		{"shard-buffer-mb", "shard_buffer_mb", cfg.ShardBufferMB},
		{"shard-rows", "shard_rows", cfg.ShardRows},
		{"max-shard-ranges", "max_shard_ranges", cfg.MaxShardRanges},
		{"batch-size", "batch_size", cfg.BatchSize},
		{"pipeline-buffer", "pipeline_buffer", cfg.PipelineBuffer},

		// Read consistency: whether the engine's snapshot statements were sent on
		// each read connection. The record has to say it, because the value decides
		// what the server saw.
		{"snapshot-consistency", "snapshot_consistency", cfg.SnapshotConsistency},

		// Charset
		{"default-charset", "default_charset", cfg.DefaultCharset},

		// SQL layout. Two fields only: a SQL export is data-only, so the layout
		// knobs are the statement budget and whether rows merge. Table structure
		// is not this command's business (`imex show tab` produces it).
		{"statement-size", "statement_size", cfg.StatementSize},
		{"extended-insert", "extended_insert", cfg.ExtendedInsert},

		// Parquet layout: the codec name is what the footer records, so the record
		// reports it verbatim (none means the pages are written uncompressed).
		{"parquet-compression", "parquet_compression", cfg.ParquetCompression},

		// DEL layout
		{"char-del", "char_del", cfg.DelModifier.CharDel},
		{"col-del", "col_del", cfg.DelModifier.ColDel},
		{"row-del", "row_del", cfg.DelModifier.RowDel},
		{"escape", "escape", cfg.DelModifier.Escape},
		{"timestamp-fmt", "timestamp_fmt", cfg.DelModifier.TimestampFmt},
		{"date-fmt", "date_fmt", cfg.DelModifier.DateFmt},
		// The flag name is the scope-registry key; the record key stays
		// no_col_names so a --format-filtered record reads exactly as it did
		// before the option was renamed from --no-col-names to --header.
		{"header", "no_col_names", cfg.DelModifier.NoColNames},

		// Binary encoding, as the run will actually apply it: the option says
		// what was asked for (auto/hex/raw), this says what the writer will do.
		// The flag name is the scope-registry key; the record key stays hex_blob
		// so a --format-filtered record reads exactly as it did before.
		{"blob-encoding", "hex_blob", hex},

		// Logging
		{"log-level", "log_level", cfg.LogLevel},
		{"progress-interval", "progress_interval", cfg.EffectiveProgressInterval()},
	}

	scopes := config.ExportOptionScopes()
	args := make([]interface{}, 0, len(fields)*2)
	for _, f := range fields {
		if !scopes.AppliesTo(f.flag, cfg.Format) {
			continue
		}
		// query_file is an origin marker, not a setting: an empty one means the
		// query came from -q and the field has nothing to say.
		if f.key == "query_file" && cfg.QueryFile == "" {
			continue
		}
		args = append(args, f.key, f.value)
		if f.key != "shard_key" {
			continue
		}
		// shard_key reports what was asked for, like every other field here. When
		// the run cannot use it at all — a single-threaded export is the only
		// consumer of a shard key — the record also says so, because a bare
		// shard_key=nosuchcol otherwise reads as a setting the run applies. A
		// parallel run that later falls back prints no field here (threads>1 looked
		// usable when the record was written) and gets the same warning from
		// exportSingle before it streams a single row.
		if cfg.ShardKey != "" && cfg.Threads <= 1 {
			args = append(args, "shard_key_ignored", true)
		}
	}
	// Multi-address runs name every endpoint; a single-address run adds
	// nothing, so its record stays byte-for-byte what it was.
	if len(cfg.Addrs) > 1 {
		args = append(args, "endpoints", config.FormatAddrs(cfg.Addrs))
	}
	return args
}
