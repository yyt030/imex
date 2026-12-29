package common

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Seconds renders a wall-clock duration the way every timing record in the
// command log is meant to read: plain seconds with three decimal places, fixed
// unit, so "0.842s" and "12.350s" sort and grep alike instead of the mixed
// "45s" / "1.234s" / "2.5ms" that time.Duration.String() produces when the value
// crosses unit boundaries. Used for both the periodic progress "elapsed" field
// and the completion "duration" field, per the operator request that the final
// total time read in seconds with three decimals.
func Seconds(d time.Duration) string {
	return fmt.Sprintf("%.3fs", d.Seconds())
}

// DebugEnabled reports whether the global logger will emit a debug record.
// Callers that must assemble extra attributes (a worker id and shard index next
// to the statement, for instance) guard on this so they do no work — and log no
// line — unless --log-level is debug.
func DebugEnabled() bool {
	return Logger.Enabled(context.Background(), slog.LevelDebug)
}

// LogInteractionSQL records, at the debug level, one statement the tool
// sends to the server as part of the export/import *conversation* — schema and
// metadata lookups (SHOW CREATE, INFORMATION_SCHEMA probes, MIN/MAX bounds,
// shard boundary probes), the per-shard SELECT the parallel export runs,
// structural DDL a SQL dump carries, the consistent-snapshot statements, and the
// metadata query a list subcommand runs.
//
// These are few in number: one record per statement, so the count grows with
// tables, shards and batches, never with rows. Measured against a 200,000-row SQL
// dump import the whole trace is 4 records; a 4-thread, 8-shard export of the
// same table is 32, because each shard connection opens its own snapshot. The
// default --log-level info keeps the command log quiet; --log-level debug turns
// the trace on when "what did the tool actually send" is the first thing to
// check after an import or export misbehaves on a real server.
//
// Bulk data statements are deliberately NOT routed here. A parallel import's
// batched INSERTs run into the millions, and the operator asked specifically to
// keep those out. Callers handle data-path diagnostics through FailingSQL on
// error instead.
//
// The statement is rendered through InteractionSQLPreview: by default bound
// values stay redacted to type/length tags, and --echo-sql-values opts into
// inlining them (same switch as the failing-SQL echo). Either way the text is
// clipped to MaxSQLInteractionPreview so a caller-supplied multi-kilobyte query
// repeated across shard SELECTs cannot turn the log into the biggest file of the
// run. The default redaction is why the trace is safe to write to a --messages
// file; with the switch on, real values DO reach those sinks by explicit opt-in.
func LogInteractionSQL(query string, args ...interface{}) {
	if !DebugEnabled() {
		return
	}
	Logger.Debug("db interaction", "sql", InteractionSQLPreview(query, args))
}
