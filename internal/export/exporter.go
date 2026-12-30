package export

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// Exporter handles data export operations
type Exporter struct {
	config    *config.ExportConfig
	be        backend.Backend
	db        *sql.DB
	sqlParser *SQLParser
	stats     *common.Stats

	// connectDur is the dial + ping + consistent-snapshot cost measured before
	// Export starts. It is reported as its own field because the run's duration
	// starts after it: on a remote server this is often the largest fixed cost
	// of a small export, and an operator reading "0.02s" for a five-row query
	// needs to see where the other second went.
	connectDur time.Duration

	// openShard overrides how a parallel export shard dials the server. Tests set
	// it to an in-process connector so the order in which a shard releases its
	// connection and hands over its tail bytes can be observed without a
	// database (see TestExportShard_ReleasesConnectionBeforePipeDrain).
	openShard func() (*sql.DB, error)

	// stopMonitor ends the periodic progress record. It is held on the struct
	// because the completion summary is logged by the export methods, which must
	// stop the monitor first: a progress record after "export completed" reads as
	// a run that is still going.
	stopMonitor func()
}

// NewExporter creates a new exporter instance
func NewExporter(cfg *config.ExportConfig) (*Exporter, error) {
	// The parameters go out before the connection is dialled: this is the record
	// an operator reads when the run cannot reach the server at all, so it must
	// not depend on the dial succeeding.
	logExportConfig(cfg)

	// The engine decides everything below: which driver to open, which statement
	// opens the consistent read, which type vocabulary the writers classify
	// against. --engine is validated as a usage error in cmd, so an unknown value
	// cannot reach here from the CLI; this check is for library callers.
	be, err := backend.ForConfig(&cfg.Config)
	if err != nil {
		return nil, err
	}

	dialStart := time.Now()
	db, err := backend.OpenWithFailover(be, &cfg.Config)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to database")
	}

	// Configure connection pool for optimal performance
	db.SetMaxOpenConns(1) // Single-threaded export uses one connection
	db.SetMaxIdleConns(1)
	// The consistent snapshot, when --snapshot-consistency asked for one, is
	// started with a raw START TRANSACTION, so the connection carrying it goes back
	// to the idle pool between statements. Ageing it would let database/sql close
	// it as "idle", which silently rolls the snapshot back and continues reading
	// without consistency. Export pools are therefore not aged in either mode — the
	// option can be turned on by any run; only import pools are (see
	// common.ApplyPoolHardening).
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)

	// Test the connection. Only a failure a reconnect can heal is retried; a
	// server rejection (bad credentials, unknown database, unknown session
	// variable) returns on the first try — see common.PingWithRetry. Before this,
	// a typo in --session-var or a wrong password waited a fixed 6 seconds and was
	// reported as a connectivity failure.
	// A cancellable context is what lets a driver with no socket deadline of its
	// own (Dameng) abort a stuck login handshake; see common.PingWithRetry.
	pingCtx, cancelPing := context.WithTimeout(context.Background(), cfg.ConnectTimeout)
	defer cancelPing()
	if pingErr := common.PingWithRetry(pingCtx, db, be.TransientError); pingErr != nil {
		db.Close()
		return nil, pingErr
	}

	// Open the consistent read, but only when the run asked for one: the default
	// sends no isolation statement at all (see config.ExportConfig.SnapshotConsistency),
	// because the read is one statement and the server takes its snapshot there
	// anyway. When it is on, each engine names its own steps and each step carries
	// the warning wording the tool has always used for it, so an opted-in MySQL run
	// logs exactly what it logged before the option existed.
	for _, step := range snapshotSteps(be, cfg.SnapshotConsistency) {
		common.LogInteractionSQL(step.SQL)
		if _, err := db.Exec(step.SQL); err != nil {
			common.Logger.Warn(step.Warn, "error", err)
		}
	}

	return &Exporter{
		config:     cfg,
		be:         be,
		db:         db,
		sqlParser:  NewSQLParser(),
		connectDur: time.Since(dialStart),
	}, nil
}

// backend returns the engine driver for this run. Exporter literals built by
// tests and by library callers that skip NewExporter have no engine recorded, so
// the accessor falls back to MySQL — the engine every existing caller means —
// instead of dereferencing a nil interface.
func (e *Exporter) backend() backend.Backend {
	if e.be == nil {
		return backend.Must(backend.EngineMySQL)
	}
	return e.be
}

// snapshotSteps resolves what one connection runs to open a consistent read:
// the engine's own steps when the run opted into --snapshot-consistency, and
// nothing when it did not, which is the default. Returning the empty list rather
// than branching at the call sites keeps the two loops — the main export pool and
// every shard connection — in one shape, so an opted-in run logs and warns exactly
// as it did before the option existed.
func snapshotSteps(be backend.Backend, enabled bool) []backend.SnapshotStep {
	if !enabled {
		return nil
	}
	return be.SnapshotSteps()
}

// sqlDialect resolves --sql-dialect for a `-f sql` run. An explicit mysql, pg or
// dm wins; auto (the default, and an empty value) follows the connected engine,
// so a MySQL run keeps emitting MySQL bytes byte for byte, a PostgreSQL run emits
// PostgreSQL bytes, and a Dameng run emits the Oracle-compatible grammar. The
// matching import-side reader is dialect-aware too, so a Dameng `-f sql` dump
// round-trips back into Dameng.
//
// Gauss speaks the PostgreSQL wire protocol and its SQL dump is a pg dump: gauss
// joins pg in config.NativeDialect rather than falling through to MySQL. The
// importer's sqlDialect reads the same helper — a dump written with double-quoted
// identifiers must be read back with the pg grammar, or the round-trip breaks on
// the first quoted name.
func (e *Exporter) sqlDialect() config.SQLDialect {
	return resolveSQLDialect(e.config, string(e.backend().Engine()))
}

// Close closes the exporter and releases resources
func (e *Exporter) Close() error {
	if e.db != nil {
		return e.db.Close()
	}
	return nil
}

// Export performs the export operation
func (e *Exporter) Export(ctx context.Context) error {
	startTime := time.Now()
	e.stats = common.NewStats()
	e.stopMonitor = common.StartMonitor(ctx, e.config.EffectiveProgressInterval(), e.stats, func(prev, curr common.StatsSnapshot) {
		common.Logger.Info("export progress",
			"rows", curr.Processed,
			"rate", fmt.Sprintf("%.2f rows/sec", curr.RatePerSec()),
			"interval_rate", fmt.Sprintf("%.2f rows/sec", curr.IntervalRate(prev)),
			"elapsed", common.Seconds(curr.Elapsed),
		)
	})
	defer e.stopMonitor()

	// --format sql writes CREATE TABLE plus INSERT statements aimed at one
	// concrete table, so a join, CTE, or derived-table result cannot be
	// represented. Reject it here, before the output file is created.
	if e.config.Format == "sql" {
		if _, err := e.sqlParser.SimpleTableName(e.config.Query); err != nil {
			return err
		}
	}

	// --no-merge describes a parallel run that writes several standalone files.
	// The CLI rejects the unusable combinations; these checks keep a library
	// caller that builds ExportConfig by hand on the same contract.
	if e.config.NoMerge {
		if e.config.Format == config.FormatParquet {
			return errors.Errorf("--no-merge cannot be used with --format parquet: %s", config.NoMergeReason)
		}
		if e.config.Threads <= 1 {
			return errors.Errorf("--no-merge requires --threads > 1")
		}
	}

	// Check if output file exists and --no-overwrite is set
	if e.config.NoOverwrite {
		if e.config.NoMerge {
			if existing, ok := existingNoMergeOutput(e.config.Output); ok {
				return errors.Errorf("output file %s already exists, remove --no-overwrite to overwrite", existing)
			}
			// A runtime fallback to single-threaded export writes --output, so it
			// must not silently overwrite an existing file either.
			if _, err := os.Stat(e.config.Output); err == nil {
				return errors.Errorf("output file %s already exists, remove --no-overwrite to overwrite", e.config.Output)
			}
		} else if _, err := os.Stat(e.config.Output); err == nil {
			return errors.Errorf("output file %s already exists, remove --no-overwrite to overwrite", e.config.Output)
		}
	}

	// Check if parallel export is requested
	if e.config.Threads > 1 {
		return e.exportParallel(ctx, startTime)
	}

	// Single-threaded export
	return e.exportSingle(ctx, startTime)
}

// removeIncompleteOutput drops the output file a failed run left behind, so that
// both export paths keep the same promise: the file either holds the whole dump
// or is not there. It is only called after the output file has been created, so
// a failure before that point cannot delete a pre-existing file.
func (e *Exporter) removeIncompleteOutput() {
	switch err := os.Remove(e.config.Output); {
	case err == nil:
		common.Logger.Warn("incomplete output file removed", "output", e.config.Output)
	case os.IsNotExist(err):
		// Already gone: nothing to clean up.
	default:
		common.Logger.Warn("failed to remove incomplete output file", "output", e.config.Output, "error", err)
	}
}

// warnIfShardKeyIgnored says out loud what the single-threaded path does with a
// requested shard key: nothing. Only exportParallel samples a key to cut the query
// into ranges, so an operator who set --shard-key and ended up here — through
// --threads 1, or because a join/CTE or an unsplittable result fell back — would
// otherwise read the configuration record's shard_key field as a promise the run
// does not keep. It is a WARN and not a usage error because the run is still
// correct: the query it exports is the query that gets exported, only the
// parallelism was never going to happen. The sharded path is also the only one that
// validates the column, so an unknown key never reaches here as an error.
func (e *Exporter) warnIfShardKeyIgnored() {
	if e.config.ShardKey == "" {
		return
	}
	common.Logger.Warn("single-threaded export ignores --shard-key",
		"shard_key", e.config.ShardKey,
		"threads", e.config.Threads,
		"fallback", e.config.Threads > 1,
		"hint", "a shard key only drives a parallel export: raise --threads above 1 with a single-table query, or drop --shard-key")
}

// exportSingle performs single-threaded export with pipeline optimization
func (e *Exporter) exportSingle(ctx context.Context, startTime time.Time) (err error) {
	e.warnIfShardKeyIgnored()
	if e.config.NoMerge {
		common.Logger.Warn("--no-merge ignored: single-threaded export writes one file",
			"output", e.config.Output,
			"hint", "--no-merge only applies when parallel export actually splits into several shards")
	}

	// Execute query with attribution tag
	taggedQuery := common.TagSQL(e.config.Query)
	common.LogInteractionSQL(e.config.Query)
	queryStart := time.Now()
	rows, err := e.db.QueryContext(ctx, taggedQuery)
	if err != nil {
		preview := common.SQLPreview(e.config.Query, nil)
		common.Logger.Error("query failed", "error", err, "sql", preview)
		return errors.Wrapf(err, "failed to execute query (SQL: %s)", preview)
	}
	defer rows.Close()

	// Get column information
	columns, err := rows.Columns()
	if err != nil {
		return errors.Wrap(err, "failed to get columns")
	}

	// YEAR normalization: MySQL/MariaDB text protocol sends YEAR(0000) as the
	// raw string "0". Re-importing "0" as a string literal triggers the server's
	// 2-digit YEAR rule ("0" -> 2000), silently corrupting the value. Detect
	// YEAR columns and rewrite the raw "0" to "0000" at export time; this is a
	// stable representation across all three formats (DEL, SQL, Parquet).
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return errors.Wrap(err, "failed to get column types")
	}
	isYear := make([]bool, len(columns))
	anyYear := false
	for i, ct := range colTypes {
		if strings.EqualFold(ct.DatabaseTypeName(), "YEAR") {
			isYear[i] = true
			anyYear = true
		}
	}

	// Compute effective hex-blob setting and log the decision.
	// --blob-encoding hex forces on, raw forces off; auto (the default, and an
	// empty value from a library caller) lets the engine and charset decide.
	// Cell fixups rewrite the values the driver hands back into the text this
	// engine's dump format is defined to carry. MySQL needs none (its text
	// protocol already sends the stored bytes), so the slice is all nils there and
	// the check below costs one nil compare per cell.
	fixups := e.backend().CellFixups(colTypes)

	binaryFlags := e.backend().BinaryFlags(colTypes)
	hex := effectiveHexBlob(e.config)
	enc := config.BlobEncoding(e.config.BlobEncoding)
	if hex && enc != config.BlobEncodingHex && enc != config.BlobEncodingRaw {
		// Auto-enabled by charset: log info
		common.Logger.Info("hex-blob auto-enabled by charset", "charset", e.config.DefaultCharset)
	}
	if enc == config.BlobEncodingRaw && config.HexBlobForCharset(e.config.DefaultCharset) {
		// Explicit raw with non-utf8mb4 charset: warn about potential corruption
		common.Logger.Warn("hex-blob explicitly disabled with non-utf8mb4 charset; raw binary bytes may be corrupted by charset conversion", "charset", e.config.DefaultCharset)
	}

	// Create output file
	outputFile, err := os.Create(e.config.Output)
	if err != nil {
		return errors.Wrap(err, "failed to create output file")
	}
	// A dump is either complete or absent. Once the output file exists, every
	// later failure has to take it along, exactly as the parallel path already
	// does: a truncated file carries the dump's name and looks finished. This
	// defer is registered before the Close below so that Close runs first, which
	// is what lets the removal succeed on Windows as well.
	defer func() {
		if err != nil {
			e.removeIncompleteOutput()
		}
	}()

	defer outputFile.Close()

	// File-level compression wraps the whole DEL/SQL byte stream in one frame.
	// Every writer below (and the footer) goes through out; the closer flushes
	// the codec epilogue and is deferred as a backstop for early returns, then
	// called explicitly after the footer on the success path. With --compress
	// none both are no-ops and bytes are unchanged.
	out, closeCompressor := newCompressor(outputFile, e.config)
	defer func() { _ = closeCompressor() }()

	// Create appropriate writer based on format
	var writer Writer
	switch e.config.Format {
	case "del":
		delWriter := NewDelWriter(out, &e.config.DelModifier, !e.config.DelModifier.NoColNames, e.backend().ColumnKinds(colTypes))
		delWriter.SetBinaryFormat(binaryFlags, hex)
		writer = delWriter
	case "sql":
		tableName, err := e.sqlParser.ExtractTableName(e.config.Query)
		if err != nil {
			return errors.Wrap(err, "failed to extract table name")
		}
		sqlWriter := NewSQLWriter(out, tableName, columns, e.config.StatementSize)
		sqlHex := sqlBinaryHex(e.config, string(e.backend().Engine()), hex)
		if sqlHex && !hex {
			// The dialect, not the source engine, is what forced hex here; say so,
			// because --blob-encoding raw reads like an instruction to keep bytes
			// verbatim.
			common.Logger.Info("binary columns encoded as hex literals for the SQL dialect", "dialect", string(e.sqlDialect()))
		}
		sqlWriter.SetBinaryFormat(binaryFlags, sqlHex)
		sqlWriter.SetColumnKinds(e.backend().ColumnKinds(colTypes))
		sqlWriter.SetSingleRowInsert(!e.config.ExtendedInsert)
		sqlWriter.SetDialect(e.sqlDialect())
		sqlWriter.SetBooleanFlags(e.backend().BooleanFlags(colTypes))
		writer = sqlWriter
	case "parquet":
		parquetWriter, err := NewParquetWriter(outputFile, columns, binaryFlags, e.config.Compress)
		if err != nil {
			return errors.Wrap(err, "failed to create parquet writer")
		}
		writer = parquetWriter
	default:
		return errors.Errorf("unsupported format: %s", e.config.Format)
	}

	defer releaseWriter(writer)

	// Write header/columns
	if err := writer.WriteHeader(columns); err != nil {
		return errors.Wrap(err, "failed to write header")
	}

	// Pipeline: Reader goroutine → Channel → Writer (main goroutine)
	type rowBatch struct {
		// flat holds a batch's row headers back to back: row r's values are
		// flat[r*ncols:(r+1)*ncols], and only the first rows entries are live.
		// Blocks and value chunks come from pools because the writer finishes
		// with a batch before the reader can fill it again.
		flat   []sql.RawBytes
		rows   int
		chunks [][]byte
	}

	batchSize := e.config.BatchSize
	if batchSize <= 0 {
		batchSize = config.DefaultBatchSize
	}
	pipelineBuffer := e.config.PipelineBuffer
	if pipelineBuffer < 0 {
		pipelineBuffer = config.DefaultPipelineBuffer
	}
	rowCh := make(chan rowBatch, pipelineBuffer)
	errCh := make(chan error, 1)

	ncols := len(columns)

	// Header blocks and value chunks are the reader's only per-batch garbage.
	// Before pooling, every row allocated its own header slice and every value
	// its own bytes: 3,000,000 rows of three columns allocated 409 MB in
	// ~9,000,000 objects. A block and a 64 KiB chunk turn that into one
	// allocation per batch (about 3,000 batches) plus reuse.
	blockPool := &sync.Pool{New: func() any {
		return make([]sql.RawBytes, batchSize*ncols)
	}}
	const chunkSize = 64 * 1024
	chunkPool := &sync.Pool{New: func() any {
		return make([]byte, 0, chunkSize)
	}}
	yearZero := []byte("0000")

	// firstRowAt is set once, by the reader, on the first row the server hands
	// back: the gap between executing the query and that moment is the query's
	// own latency (a filesort, a lock wait, a cold buffer pool), which is
	// invisible in a single end-to-end duration. The write below reads it after
	// rowCh is closed, so the channel close is the only synchronisation needed.
	var firstRowAt time.Time

	// Stage 1: Reader goroutine - 从数据库读取数据
	//
	// sql.RawBytes is only valid until the next rows.Next() call because the
	// driver reuses its read buffer. Since rows are handed off to another
	// goroutine through a channel, every value must be copied out here before
	// it is sent, otherwise the writer later observes the last row's bytes.
	go func() {
		defer close(rowCh)

		stall := common.NewStallWatch(scanStallThreshold)
		seen := int64(0)

		valuePtrs := make([]interface{}, ncols)
		rawValues := make([]sql.RawBytes, ncols)
		for i := range rawValues {
			valuePtrs[i] = &rawValues[i]
		}

		flat := blockPool.Get().([]sql.RawBytes)
		var chunks [][]byte
		cur := chunkPool.Get().([]byte)
		chunks = append(chunks, cur)
		nrows := 0

		// flush hands the filled batch over and starts the next one. It reports
		// false when the context ended first.
		flush := func() bool {
			select {
			case rowCh <- rowBatch{flat: flat, rows: nrows, chunks: chunks}:
			case <-ctx.Done():
				errCh <- ctx.Err()
				return false
			}
			flat = blockPool.Get().([]sql.RawBytes)
			chunks = nil
			cur = chunkPool.Get().([]byte)
			chunks = append(chunks, cur)
			nrows = 0
			return true
		}

		for rows.Next() {
			seen++
			if gap, stalled := stall.Observe(); stalled {
				common.Logger.Warn("export scan stalled",
					"rows_so_far", seen, "gap", common.Seconds(gap),
					"hint", "no row arrived for this long: a filesort, a lock wait or a stalled socket is holding the scan")
			}
			if firstRowAt.IsZero() {
				firstRowAt = time.Now()
			}
			if err := rows.Scan(valuePtrs...); err != nil {
				errCh <- errors.Wrap(err, "failed to scan row")
				return
			}

			// Copy each RawBytes into the batch's chunk. nil stays nil (NULL).
			// The row window is cleared first because pooled headers carry the
			// previous batch's pointers.
			row := flat[nrows*ncols : (nrows+1)*ncols]
			for i := range row {
				row[i] = nil
			}
			for i, v := range rawValues {
				if v == nil {
					continue
				}
				// Normalize YEAR(0000): the text protocol returns "0", which
				// re-imports as 2000. Rewrite the bare "0" to "0000".
				if anyYear && isYear[i] && len(v) == 1 && v[0] == '0' {
					v = yearZero
				}
				if fix := fixups[i]; fix != nil {
					v = fix(v)
				}
				if cap(cur)-len(cur) < len(v) {
					cur = chunkPool.Get().([]byte)
					if cap(cur) < len(v) {
						// A single value larger than the pool's chunk: size the
						// chunk to it and leave it out of the pool on return.
						cur = make([]byte, 0, len(v))
					}
					chunks = append(chunks, cur)
				}
				start := len(cur)
				cur = append(cur, v...)
				row[i] = cur[start:len(cur)]
			}
			nrows++

			// 批量发送
			if nrows >= batchSize {
				if !flush() {
					return
				}
			}
		}

		// 发送剩余数据
		if nrows > 0 {
			if !flush() {
				return
			}
		} else {
			// The unused tail batch is never sent; return its buffers now.
			blockPool.Put(flat)
			for _, c := range chunks {
				if cap(c) == chunkSize {
					chunkPool.Put(c[:0])
				}
			}
		}

		// 检查迭代错误
		if err := rows.Err(); err != nil {
			errCh <- errors.Wrap(err, "row iteration error")
		}
	}()

	// Stage 2: Writer (main goroutine) - 写入文件
	rowCount := int64(0)

	for batch := range rowCh {
		for r := 0; r < batch.rows; r++ {
			if err := writer.WriteRawRow(batch.flat[r*ncols : (r+1)*ncols]); err != nil {
				return errors.Wrap(err, "failed to write row")
			}
		}

		rowCount += int64(batch.rows)
		// One atomic per batch rather than per row: the counter is read by the
		// progress ticker, which cannot resolve a 1,000-row difference anyway.
		e.stats.AddProcessed(int64(batch.rows))

		blockPool.Put(batch.flat)
		for _, c := range batch.chunks {
			if cap(c) == chunkSize {
				chunkPool.Put(c[:0])
			}
		}
	}

	// 检查 reader goroutine 的错误
	select {
	case err := <-errCh:
		return err
	default:
	}

	loopEnd := time.Now()

	// The footer and the close are timed as their own segment: a parquet footer
	// re-encodes the last row group and a close flushes whatever the OS still
	// holds, so on a large export or a network filesystem they can take longer
	// than the last million rows. Closing here (rather than only in the deferred
	// Close) is what makes that time attributable; the deferred Close then finds
	// the file already closed and is a no-op.
	finishStart := time.Now()
	if err := writer.WriteFooter(); err != nil {
		return errors.Wrap(err, "failed to write footer")
	}
	// Flush the compression frame epilogue BEFORE closing the file: the footer
	// bytes went into the compressor and must be drained to the file first.
	if err := closeCompressor(); err != nil {
		return err
	}
	if cerr := outputFile.Close(); cerr != nil {
		return errors.Wrap(cerr, "failed to close output file")
	}
	finishDur := time.Since(finishStart)

	duration := time.Since(startTime)

	// The four segments partition the run: setup (connect, snapshot and metadata
	// up to the query), first_row (query execution, output file creation and
	// header write up to the first row), write (first row to the last row
	// written) and finish (footer + close). A slow query is therefore visible
	// even when it returns five rows.
	setupDur := queryStart.Sub(startTime)
	firstRowDur := loopEnd.Sub(queryStart)
	writeDur := time.Duration(0)
	if !firstRowAt.IsZero() {
		firstRowDur = firstRowAt.Sub(queryStart)
		writeDur = loopEnd.Sub(firstRowAt)
	}

	// Stop the progress ticker before the summary and take its drained counters:
	// a run must not end on a "progress" record, which reads as a job that is
	// still going.
	e.stopMonitor()

	common.Logger.Info("export completed", "rows", rowCount, "bytes", common.FileSize(e.config.Output), "output", e.config.Output, "duration", common.Seconds(duration), "rate", fmt.Sprintf("%.2f rows/sec", float64(rowCount)/duration.Seconds()),
		"connect", common.Seconds(e.connectDur), "setup", common.Seconds(setupDur),
		"first_row", common.Seconds(firstRowDur), "write", common.Seconds(writeDur), "finish", common.Seconds(finishDur))

	return nil
}

// exportParallel performs parallel export with multiple threads
func (e *Exporter) exportParallel(ctx context.Context, startTime time.Time) error {
	// Parquet shard files cannot be concatenated, so parallel export would
	// require re-encoding every row. Fall back to single-threaded export.
	if e.config.Format == "parquet" {
		common.Logger.Info("parallel export is not supported for parquet format, using single-threaded export")
		return e.exportSingle(ctx, startTime)
	}

	// Check if query has complex features that don't work well with sharding
	if hasComplex, feature := e.sqlParser.HasComplexFeatures(e.config.Query); hasComplex {
		common.Logger.Warn("query has complex features, falling back to single-threaded export", "feature", feature)
		return e.exportSingle(ctx, startTime)
	}

	// A user-supplied ORDER BY cannot be honoured by a range-sharded export:
	// shards are concatenated in key-range order, which would silently replace
	// the requested ordering with the sharding key's. Fall back so the query
	// runs verbatim and keeps its order. This is the single-threaded half of the
	// ordering contract whose sharded half is orderByShardKey — without it,
	// `ORDER BY <other column>` exported differently at --threads 1 and >1.
	if e.sqlParser.HasOrderBy(e.config.Query) {
		common.Logger.Warn("query has ORDER BY, using single-threaded export to preserve the requested row order",
			"threads", e.config.Threads,
			"hint", "drop the ORDER BY (parallel export orders by shard key) to keep parallelism")
		return e.exportSingle(ctx, startTime)
	}

	// Extract the table the query reads from, with the schema it named. A query
	// that says `FROM otherdb.t` reads otherdb.t whatever --database is, so the
	// schema travels with the target: the key space, the statistics and the MIN/MAX
	// bounds all have to come from the same table the shards will read, or the
	// ranges would not cover the rows the query returns. With no qualifier the
	// connection's own database (--database) still answers, as before.
	schema, tableName, err := e.sqlParser.ExtractTableRef(e.config.Query)
	if err != nil {
		common.Logger.Warn("failed to extract table name, falling back to single-threaded export", "error", err)
		return e.exportSingle(ctx, startTime)
	}
	target := shardTarget{schema: schema, table: tableName, be: e.backend()}

	// Detect shard key. An explicit --shard-key that the server does not have is a
	// refused request, not a hint: silently exporting single-threaded would report
	// success while dropping the instruction, and the user would see a run that is
	// several times slower with no reason. Auto-detection keeps its fallback.
	shardInfo, err := DetectShardKey(e.db, e.backend(), target, e.config.ShardKey)
	if err != nil {
		if e.config.ShardKey != "" {
			return common.Usagef("invalid --shard-key %q for table %q: %v", e.config.ShardKey, target.display(), err)
		}
		common.Logger.Warn("failed to detect shard key, falling back to single-threaded export", "error", err)
		return e.exportSingle(ctx, startTime)
	}

	common.Logger.Info("parallel export detected", "table", target.display(), "shard_key", shardInfo.Columns, "threads", e.config.Threads)

	// Every shard worker holds its own connection, so a thread count above the
	// server's ceiling is a likely mid-run failure rather than a slowdown. The
	// CLI bound (1..256) knows nothing about the target, which is why this is read
	// from the server and reported here instead of being validated statically.
	if maxConns, err := common.MaxConnections(ctx, e.db, e.backend().MaxConnectionsSQL()); err == nil {
		if need := e.config.Threads + 1; maxConns > 0 && need > maxConns {
			common.Logger.Warn("workers exceed the server connection limit, workers that cannot connect will retry and may fail the export",
				"threads", e.config.Threads, "connections_needed", need, "max_connections", maxConns,
				"hint", "lower --threads, or raise max_connections on the server")
		}
	} else {
		common.Logger.Debug("could not read max_connections", "error", err)
	}

	// Plan the ranges. The step is fixed at --shard-rows (default 1M):
	// EXPLAIN supplies the filtered row count and range count = ceil(total/step),
	// so the data volume — not --threads — decides how many ranges exist.
	// --threads only bounds worker concurrency below. When no usable estimate
	// is available the planner returns nil and the run degrades to single-threaded.
	step := e.config.ShardRows
	if step <= 0 {
		step = config.DefaultShardRows
	}
	maxRanges := e.config.MaxShardRanges
	if maxRanges < 1 {
		maxRanges = config.DefaultMaxShardRanges
	}
	plan := planProbe(e.db, e.backend(), target, shardInfo, e.config.Query, e.sqlParser, step, maxRanges)
	if plan == nil {
		return e.exportSingle(ctx, startTime)
	}

	// Probe the FIRST boundary synchronously, before creating the output file
	// or starting any worker. If the filtered result set cannot be split at all,
	// degrade here so exportSingle starts from a clean, unwritten output file.
	// Every later boundary is discovered in the producer goroutine below and
	// overlaps with the export of the ranges already determined — the pipeline.
	firstBoundary, ok := probeOneBoundary(e.db, e.sqlParser, e.config.Query, e.backend(), shardInfo, nil, plan.step)
	if !ok {
		common.Logger.Warn("keyset probe found no boundary, falling back to single-threaded export")
		return e.exportSingle(ctx, startTime)
	}

	// Parallel export writes one temporary file per shard and merges them after
	// every worker finishes. A bounded in-memory queue used to sit between the
	// workers and a single writer; when the final writer fell behind (a slow
	// disk, a large earlier shard), the queue filled, the producers blocked on
	// their next emit, rows.Next() stopped being called, and the idle sockets
	// were either reported as a scan stall or reaped by a cloud LB/NAT — surfacing
	// as a MySQL "invalid connection" (packets.go). A file per shard removes that
	// coupling: each worker writes at disk speed to its own file, so no worker
	// ever waits for another shard's writer.
	if e.pipelineOptionsIgnoredByParallel() {
		common.Logger.Info("parallel export ignores pipeline options",
			"batch_size", e.config.BatchSize,
			"pipeline_buffer", e.config.PipelineBuffer,
			"applies_to", "single-threaded export only")
	}
	// Every run gets a unique tag from its decimal PID and Base36 start second,
	// so two processes exporting to the same destination never share scratch names.
	runTag := makeRunTag(os.Getpid(), startTime.Unix())
	if e.config.NoMerge {
		common.Logger.Info("parallel export writes one standalone file per shard",
			"shards", plan.numRanges, "run_tag", runTag)
	} else {
		common.Logger.Info("parallel export uses one temporary file per shard",
			"shards", plan.numRanges, "run_tag", runTag)
	}

	// Get columns from a sample query with attribution tag
	sampleQuery := e.config.Query + " LIMIT 0"
	common.LogInteractionSQL(sampleQuery)
	sampleRows, err := e.db.QueryContext(ctx, common.TagSQL(sampleQuery))
	if err != nil {
		return errors.Wrap(err, "failed to get columns")
	}
	columns, err := sampleRows.Columns()
	sampleRows.Close()
	if err != nil {
		return errors.Wrap(err, "failed to get columns")
	}

	type shardResult struct {
		workerID int
		shardIdx int
		rowCount int64
		bytes    int64
		file     string
		duration time.Duration
		err      error
	}
	resultCh := make(chan shardResult, plan.numRanges)

	// jobs carries determined ranges from the probe producer to the workers.
	// Buffered to the plan size so the producer never blocks on a slow worker:
	// it can hand off all ranges and close early, while workers drain the queue.
	type shardJob struct {
		idx int
		r   ShardRange
	}
	jobs := make(chan shardJob, plan.numRanges)

	workers := e.config.Threads
	if workers > plan.numRanges {
		workers = plan.numRanges
	}

	// Workers claim jobs off the queue as ranges become known. Each worker writes
	// its shard to its own temporary file with no bounded queue in front of it,
	// so a slow disk or an early shard can never stall another shard's scan.
	var workersWg sync.WaitGroup
	for w := 0; w < workers; w++ {
		workersWg.Add(1)
		go func(workerID int) {
			defer workersWg.Done()
			for job := range jobs {
				shardStart := time.Now()
				path := shardTempFile(e.config.Output, runTag, job.idx)
				out, err := os.Create(path)
				var rowCount, fileBytes int64
				if err != nil {
					if e.config.NoMerge {
						err = errors.Wrapf(err, "failed to create shard %d output file", job.idx)
					} else {
						err = errors.Wrapf(err, "failed to create shard %d temp file", job.idx)
					}
				} else {
					if e.config.NoMerge {
						// A no-merge part is a complete, independently importable
						// file: it gets its own header and its own compression frame,
						// so the worker writes directly to the final path with no
						// post-pass copying anything.
						compressed, closeCompressor := newCompressor(out, e.config)
						rowCount, err = e.exportShard(ctx, workerID, job.idx, shardInfo, job.r, columns, compressed, true)
						if err == nil {
							err = closeCompressor()
						} else {
							_ = closeCompressor()
						}
					} else {
						rowCount, err = e.exportShard(ctx, workerID, job.idx, shardInfo, job.r, columns, out, false)
					}
					if st, statErr := out.Stat(); statErr == nil {
						fileBytes = st.Size()
					} else if err == nil {
						err = errors.Wrapf(statErr, "failed to stat shard %d file", job.idx)
					}
					if cerr := out.Close(); cerr != nil && err == nil {
						if e.config.NoMerge {
							err = errors.Wrapf(cerr, "failed to close shard %d output file", job.idx)
						} else {
							err = errors.Wrapf(cerr, "failed to close shard %d temp file", job.idx)
						}
					}
				}
				resultCh <- shardResult{workerID: workerID, shardIdx: job.idx, rowCount: rowCount, bytes: fileBytes, file: path, duration: time.Since(shardStart), err: err}
			}
		}(w)
	}

	// Probe producer: emit each range the instant its boundary is known, so its
	// export overlaps with the next boundary's probe. The number actually emitted
	// may be smaller than planned; only those shards have temp files to merge.
	var emittedShards int64
	go func() {
		n := streamProbeRanges(ctx, e.db, e.sqlParser, e.config.Query, e.backend(), shardInfo, plan, firstBoundary,
			func(idx int, r ShardRange) {
				atomic.AddInt64(&emittedShards, 1)
				jobs <- shardJob{idx: idx, r: r}
			})
		close(jobs)
		common.Logger.Info("shard ranges from streaming keyset probe",
			"table", target.display(), "shard_key", shardInfo.Columns[0],
			"estimated_rows", plan.total, "step", plan.step, "ranges", n, "planned", plan.numRanges)
	}()

	// Everything up to the first row of the first shard — detection, the first
	// boundary probe, sampling and planning — is setup. The remaining probes
	// overlap with export and are not charged to setup.
	setupDur := time.Since(startTime)

	// All workers finish once the producer has emitted every range and closed
	// jobs. Only then is resultCh complete, so close it and drain every result.
	workersWg.Wait()
	close(resultCh)
	nShards := int(atomic.LoadInt64(&emittedShards))
	var tempFiles []string
	var noMergeFiles []string
	if e.config.NoMerge {
		noMergeFiles = make([]string, nShards)
	} else {
		tempFiles = make([]string, nShards)
		for i := range tempFiles {
			tempFiles[i] = shardTempFile(e.config.Output, runTag, i)
		}
	}

	var noMergeBytes int64
	var exportErr error
	for result := range resultCh {
		if result.err != nil {
			common.Logger.Error("shard export failed", "worker", result.workerID, "shard", result.shardIdx, "error", result.err)
			if exportErr == nil {
				exportErr = result.err
			}
		} else {
			if e.config.NoMerge {
				if result.shardIdx < 0 || result.shardIdx >= nShards {
					if exportErr == nil {
						exportErr = errors.Errorf("shard result index %d outside 0..%d", result.shardIdx, nShards-1)
					}
				} else {
					noMergeFiles[result.shardIdx] = filepath.Base(result.file)
					noMergeBytes += result.bytes
				}
			}
			common.Logger.Info("shard export completed", "worker", result.workerID, "shard", result.shardIdx,
				"rows", result.rowCount, "duration", common.Seconds(result.duration),
				"rate", fmt.Sprintf("%.2f rows/sec", rowsPerSecond(result.rowCount, result.duration)))
		}
	}

	if exportErr != nil {
		if e.config.NoMerge {
			removeNoMergeOutputs(e.config.Output, runTag)
		} else {
			removeShardTemps(tempFiles)
			e.removeIncompleteOutput()
		}
		return exportErr
	}

	if e.config.NoMerge {
		return e.finishNoMerge(noMergeFiles, noMergeBytes, workers, setupDur, startTime, runTag)
	}

	// Assemble the shards in range order into ONE compression frame written to a
	// ".sum" staging file, then rename it over the target (see mergeShardsToSum).
	// A single frame for the whole stream is what keeps a compressed parallel
	// dump byte-identical to a --threads 1 dump.
	if err := e.mergeShardsToSum(tempFiles, columns, runTag); err != nil {
		e.removeIncompleteOutput()
		return err
	}

	duration := time.Since(startTime)

	// Stop the progress ticker before the summary and take its drained counters:
	// a run must not end on a "progress" record, which reads as a job that is
	// still going.
	e.stopMonitor()

	total := e.stats.Snapshot()
	common.Logger.Info("parallel export completed", "rows", total.Processed, "bytes", common.FileSize(e.config.Output), "output", e.config.Output, "shards", atomic.LoadInt64(&emittedShards), "workers", workers, "duration", common.Seconds(duration), "rate", fmt.Sprintf("%.2f rows/sec", total.RatePerSec()),
		"connect", common.Seconds(e.connectDur), "setup", common.Seconds(setupDur))

	return nil
}

// finishNoMerge logs the completion summary of a --no-merge run. Each shard
// file is already standalone (header and compression frame included), so there
// is no merge step or stale-part cleanup: the run tag keeps every run's files
// distinct, and a missing shard discards only this run's set.
func (e *Exporter) finishNoMerge(files []string, totalBytes int64, workers int, setupDur time.Duration, startTime time.Time, runTag string) error {
	for i := range files {
		if files[i] == "" {
			removeNoMergeOutputs(e.config.Output, runTag)
			return errors.Errorf("missing result for shard %d; no-merge output was discarded", i)
		}
	}

	duration := time.Since(startTime)
	e.stopMonitor()
	total := e.stats.Snapshot()
	common.Logger.Info("parallel export completed",
		"rows", total.Processed, "bytes", totalBytes, "output", e.config.Output,
		"parts", len(files), "no_merge", true,
		"shards", len(files), "workers", workers,
		"duration", common.Seconds(duration), "rate", fmt.Sprintf("%.2f rows/sec", total.RatePerSec()),
		"connect", common.Seconds(e.connectDur), "setup", common.Seconds(setupDur))
	return nil
}

// exportShard serializes one shard into its own writer. In the parallel path
// each shard owns a temporary file (see exportParallel): writing straight to a
// file with no bounded queue in between removes the head-of-line blocking that
// made a slow final writer stall every producer's rows.Next() — and the idle
// sockets that follow — on large exports. out is io.Writer so callers can hand
// it a file (parallel) or, in tests, any buffered sink. The caller owns closing
// out; exportShard only writes bytes and manages its database connection.
func (e *Exporter) exportShard(ctx context.Context, workerID int, shardIdx int, shardInfo *ShardInfo, shardRange ShardRange, columns []string, out io.Writer, standalone bool) (rowCount int64, err error) {
	common.Logger.Info("shard export begin", "worker", workerID, "shard", shardIdx)

	// Build shard-specific query using SQL parser, rendered in the grammar of the
	// engine that has to run it: the MySQL parser hands back backticks and
	// backslash escapes that PostgreSQL and Dameng read as syntax errors.
	shardQuery, err := e.sqlParser.BuildShardedQueryFor(e.config.Query, shardInfo, shardRange, e.backend())
	if err != nil {
		return 0, errors.Wrap(err, "failed to build sharded query")
	}

	// Create separate database connection for this shard
	db, err := e.openShardConn(workerID, shardIdx)
	if err != nil {
		return 0, errors.Wrap(err, "failed to create shard connection")
	}

	// Execute shard query with attribution tag
	taggedShardQuery := common.TagSQL(shardQuery)
	if common.DebugEnabled() {
		common.Logger.Debug("db interaction", "worker", workerID, "shard", shardIdx, "sql", common.SQLInteractionPreview(shardQuery, nil))
	}
	rows, err := db.QueryContext(ctx, taggedShardQuery)
	if err != nil {
		preview := common.SQLPreview(shardQuery, nil)
		db.Close()
		common.Logger.Error("shard query failed", "worker", workerID, "shard", shardIdx, "error", err, "sql", preview)
		return 0, errors.Wrapf(err, "failed to execute shard query (worker %d, SQL: %s)", workerID, preview)
	}

	// releaseDB ends this shard's consistent snapshot as soon as its last row is
	// in its own file. It is idempotent so the explicit call after the row loop
	// and this deferred backstop cannot double-close. Ending the snapshot here
	// (rather than at function return) keeps a read transaction and an idle
	// socket from being held through the footer flush; on a cloud link an LB/NAT
	// idle reaper can drop exactly that socket and turn a healthy shard into a
	// failed one.
	dbReleased := false
	releaseDB := func() {
		if dbReleased {
			return
		}
		dbReleased = true
		rows.Close()
		db.Close()
	}
	defer releaseDB()

	// Detect YEAR columns so "0" (the wire text for YEAR(0000)) can be
	// normalized to "0000" before writing, matching the single-threaded path.
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		return 0, errors.Wrap(err, "failed to get column types")
	}

	// Compute the writer's per-column settings for this shard. CellFixups is the
	// one the parallel path used to omit: MySQL needs none (its text protocol
	// already carries the stored bytes) so the omission was invisible there, but
	// PostgreSQL's driver renders BOOL/DATE/TIMESTAMPTZ as Go's spellings, and
	// without the fixups a sharded dump disagreed with a single-threaded one.
	fixups := e.backend().CellFixups(colTypes)
	binaryFlags := e.backend().BinaryFlags(colTypes)
	hex := effectiveHexBlob(e.config)

	// Create writer for this shard. In merge mode the preamble is written once
	// by the merge step, so a shard contributes VALUES rows only; in --no-merge
	// mode each part is a standalone file, so it writes its own header.
	var writer Writer
	switch e.config.Format {
	case "del":
		delWriter := NewDelWriter(out, &e.config.DelModifier, standalone, e.backend().ColumnKinds(colTypes))
		delWriter.SetBinaryFormat(binaryFlags, hex)
		writer = delWriter
	case "sql":
		tableName, err := e.sqlParser.ExtractTableName(e.config.Query)
		if err != nil {
			return 0, errors.Wrap(err, "failed to extract table name")
		}
		sqlWriter := NewSQLWriter(out, tableName, columns, e.config.StatementSize)
		// Same dialect-derived rule as the single-threaded path, so each shard's
		// row bytes match the corresponding threads=1 rows (the assembled dump
		// decompresses to the single-threaded content).
		sqlWriter.SetBinaryFormat(binaryFlags, sqlBinaryHex(e.config, string(e.backend().Engine()), hex))
		sqlWriter.SetColumnKinds(e.backend().ColumnKinds(colTypes))
		sqlWriter.SetSingleRowInsert(!e.config.ExtendedInsert)
		sqlWriter.SetDialect(e.sqlDialect())
		sqlWriter.SetBooleanFlags(e.backend().BooleanFlags(colTypes))
		writer = sqlWriter
	default:
		return 0, errors.Errorf("unsupported format: %s", e.config.Format)
	}
	defer releaseWriter(writer)
	if standalone {
		if err := writer.WriteHeader(columns); err != nil {
			return 0, errors.Wrap(err, "failed to write header")
		}
	}

	// Read and write rows using sql.RawBytes to avoid per-value allocation
	rawValues := make([]sql.RawBytes, len(columns))
	valuePtrs := make([]interface{}, len(columns))
	for i := range rawValues {
		valuePtrs[i] = &rawValues[i]
	}

	isYear := make([]bool, len(columns))
	anyYear := false
	for i, ct := range colTypes {
		if strings.EqualFold(ct.DatabaseTypeName(), "YEAR") {
			isYear[i] = true
			anyYear = true
		}
	}

	stall := common.NewStallWatch(scanStallThreshold)
	seen := int64(0)
	for rows.Next() {
		seen++
		if gap, stalled := stall.Observe(); stalled {
			common.Logger.Warn("export scan stalled", "worker", workerID, "shard", shardIdx,
				"rows_so_far", seen, "gap", common.Seconds(gap),
				"hint", "no row arrived for this long: a filesort, a lock wait or a stalled socket is holding the scan")
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			return 0, errors.Wrap(err, "failed to scan row")
		}

		if anyYear {
			for i := range columns {
				if isYear[i] && len(rawValues[i]) == 1 && rawValues[i][0] == '0' {
					rawValues[i] = sql.RawBytes("0000")
				}
			}
		}

		// Rewrite the driver's text into the bytes this engine's dump is defined
		// to carry, exactly as exportSingle does above. A nil fixup leaves the
		// value untouched (every MySQL column); a PostgreSQL BOOL becomes t/f and
		// its DATE/TIMESTAMP/FLOAT text becomes the server's own spelling, so the
		// assembled --threads 4 dump decompresses to the --threads 1 content.
		for i := range rawValues {
			if rawValues[i] == nil {
				continue
			}
			if fix := fixups[i]; fix != nil {
				rawValues[i] = fix(rawValues[i])
			}
		}

		if err := writer.WriteRawRow(rawValues); err != nil {
			return 0, errors.Wrap(err, "failed to write row")
		}

		rowCount++
		e.stats.AddProcessed(1)
	}

	if err := rows.Err(); err != nil {
		return 0, errors.Wrap(err, "row iteration error")
	}

	// Every row of this shard is now in its file, so the snapshot is no longer
	// needed. Release it here rather than at return: a SQL shard can still have
	// --statement-size bytes (8 MiB by default) of buffered INSERT to flush in
	// the footer, and that must not hold a read transaction open.
	releaseDB()

	// Write footer
	if err := writer.WriteFooter(); err != nil {
		return 0, errors.Wrap(err, "failed to write footer")
	}

	return rowCount, nil
}

// pipelineOptionsIgnoredByParallel reports whether the caller moved the two
// hand-off options that only exportSingle reads. Comparing against the shipped
// defaults rather than asking cobra keeps the notice with the code that ignores
// the values, and stays quiet for a run that never touched them.
func (e *Exporter) pipelineOptionsIgnoredByParallel() bool {
	return e.config.BatchSize != config.DefaultBatchSize ||
		e.config.PipelineBuffer != config.DefaultPipelineBuffer
}

// openShardConn dials the connection one parallel shard reads through. workerID
// and shardIdx dial nothing: they attribute the two consistent-snapshot
// statements this connection runs immediately after it opens, so a reader can
// tell which shard a snapshot warning refers to when shards interleave.
func (e *Exporter) openShardConn(workerID, shardIdx int) (*sql.DB, error) {
	if e.openShard != nil {
		return e.openShard()
	}
	return e.createShardConnection(workerID, shardIdx)
}

// createShardConnection creates a new database connection for a shard
func (e *Exporter) createShardConnection(workerID, shardIdx int) (*sql.DB, error) {
	db, err := backend.OpenWithFailover(e.backend(), &e.config.Config)
	if err != nil {
		return nil, err
	}
	// Same reason as the main export pool: with --snapshot-consistency this
	// connection carries a consistent snapshot opened with a raw START TRANSACTION,
	// so it must not be aged.
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)

	// Test connection
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	// Open the shard's consistent read when the run asked for one, attributing
	// both the interaction log and any warning to the worker and shard that ran
	// them.
	for _, step := range snapshotSteps(e.backend(), e.config.SnapshotConsistency) {
		if common.DebugEnabled() {
			common.Logger.Debug("db interaction", "worker", workerID, "shard", shardIdx, "sql", step.SQL)
		}
		if _, err := db.Exec(step.SQL); err != nil {
			common.Logger.Warn(step.Warn+" for shard", "worker", workerID, "shard", shardIdx, "error", err)
		}
	}

	return db, nil
}

// makeRunTag joins the decimal process id and the Base36 start second with a
// dot (e.g. "12345.tqusak" for pid 12345 at epoch 1798625468). Base36 shrinks
// the 10-digit second to 6 characters while keeping the exact same uniqueness
// guarantee as the decimal "<pid>.<unix-second>" form.
func makeRunTag(pid int, unixSec int64) string {
	return fmt.Sprintf("%d.%s", pid, base36(uint64(unixSec)))
}

const base36Alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

func base36(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [13]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = base36Alphabet[n%36]
		n /= 36
	}
	return string(buf[i:])
}

// shardTempFile is the per-shard file path, named "<output>.<run-tag>.<idx>".
// The pid+second tag makes the names unique to one process/run, so two
// concurrent exports aimed at the same destination never clobber each other's
// shards. With --no-merge these files are the final standalone outputs; in the
// default mode they are merge scratch. The trailing range index is what lets
// the merge concatenate them in key order.
func shardTempFile(output, runTag string, idx int) string {
	return fmt.Sprintf("%s.%s.%d", output, runTag, idx)
}

// removeShardTemps deletes the given scratch files, tolerating files that were
// never created or already cleaned up.
func removeShardTemps(files []string) {
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			common.Logger.Warn("failed to remove shard temp file", "file", f, "error", err)
		}
	}
}

// mergeSumFile is the assembly staging path: the whole dump is assembled here
// in ONE compression frame and the finished file is renamed over the target.
// The ".sum" suffix is the hand-off marker for a fully assembled dump and keeps
// the staging file private to this run (via runTag) under concurrent exports.
func mergeSumFile(output, runTag string) string {
	return fmt.Sprintf("%s.%s.sum", output, runTag)
}

// mergeShardsToSum assembles the shard files into the final dump. The preamble,
// every shard's bytes in range order, and the footer all pass through ONE
// file-level compression frame — so a compressed parallel dump is byte-identical
// to a compressed single-threaded one. Compressed shards are read through a
// 256 KiB bufio whose underlying writer hides the codec's io.ReaderFrom, so the
// encoder sees the same 256 KiB chunks as the serial path; uncompressed shards
// are copied in parallel straight to their precomputed offsets with WriteAt
// (avoiding copy_file_range, measured ~30x slower on overlayfs). The assembled
// file goes to a ".sum" staging path and is renamed over the target only on
// success, so readers never see a partial dump and a failure leaves no
// truncated file under the final name.
func (e *Exporter) mergeShardsToSum(tempFiles []string, columns []string, runTag string) error {
	if len(tempFiles) == 0 {
		// No range was emitted: a plain empty output is the only honest result.
		return errors.Wrap(os.WriteFile(e.config.Output, nil, 0o644), "failed to write empty output")
	}

	// Scratch shards are owned by this merge — drop them on every path, success
	// or failure, so callers (and tests) never have to clean up after us.
	defer removeShardTemps(tempFiles)

	sumFile := mergeSumFile(e.config.Output, runTag)
	outputFile, err := os.Create(sumFile)
	if err != nil {
		return errors.Wrap(err, "failed to create sum file")
	}
	closeOutput := func() { _ = outputFile.Close() }
	committed := false
	defer func() {
		closeOutput()
		if !committed {
			if err := os.Remove(sumFile); err != nil && !os.IsNotExist(err) {
				common.Logger.Warn("failed to remove incomplete sum file", "file", sumFile, "error", err)
			}
		}
	}()

	// Compression decides the copy path. With a file-level codec the whole
	// stream has to enter ONE frame with the exact Write pattern the serial
	// path produces, so shard bytes go through a 256 KiB bufio into the codec.
	// With --compress none there is no frame to preserve, so the bytes move
	// straight from the shard file to the output file in 1 MiB reads/writes —
	// far fewer syscalls than the historical 4 KiB loop without relying on
	// copy_file_range, which measured ~30x slower on the overlay filesystem
	// this tool is tested on.
	compressed := config.CompressFile(e.config.Compress)
	closeCompressor := func() error { return nil }
	var shared *bufio.Writer
	if compressed {
		var compressedOut io.Writer
		compressedOut, closeCompressor = newCompressor(outputFile, e.config)
		defer func() { _ = closeCompressor() }()
		// Hide the codec's io.ReaderFrom from bufio. Writer.ReadFrom would hand
		// the file straight to the codec once the buffer is empty, letting the
		// codec pick its own chunking and changing the compressed frame. The
		// wrapper leaves the bufio in charge: it reads directly into its own
		// 256 KiB buffer (no intermediate copy) and flushes at exact 256 KiB
		// boundaries, matching the serial writer's Write pattern.
		shared = bufio.NewWriterSize(writerOnly{compressedOut}, shardBlockSize)
	}

	// s2's snappy-compatible writer chooses its compressed block boundaries from
	// the WRITE PATTERN it sees, not just the byte stream. The serial path feeds
	// the header and all rows through exactly ONE 256 KiB bufio
	// (DelWriter/SQLWriter owns it), so the merge reproduces that pattern:
	//  1. The header is written CONTINUOUSLY into the same bufio as the data —
	//     never flushed on its own — so it is rendered to bytes first.
	//  2. Shard bytes are written in chunks no larger than the bufio capacity,
	//     so every flush is a clean 256 KiB boundary.

	// Render the header into bytes first (using the same writer logic as the
	// serial path), then feed those bytes into the destination as ordinary data.
	var header bytes.Buffer
	var footer []byte
	switch e.config.Format {
	case "del":
		if !e.config.DelModifier.NoColNames {
			w := NewDelWriter(&header, &e.config.DelModifier, true, nil)
			if err := w.WriteHeader(columns); err != nil {
				return errors.Wrap(err, "failed to write header")
			}
			if err := w.Flush(); err != nil {
				return errors.Wrap(err, "failed to flush header")
			}
			w.Release()
		}
	case "sql":
		tableName, err := e.sqlParser.ExtractTableName(e.config.Query)
		if err != nil {
			return errors.Wrap(err, "failed to extract table name")
		}
		w := NewSQLWriter(&header, tableName, columns, e.config.StatementSize)
		if err := w.WriteHeader(columns); err != nil {
			return errors.Wrap(err, "failed to write header")
		}
		if err := w.Flush(); err != nil {
			return errors.Wrap(err, "failed to flush header")
		}
		w.Release()
		// SQL's footer is buffered INSERT bytes; render it the same way and
		// append it after all shard data below.
		var fb bytes.Buffer
		fw := NewSQLWriter(&fb, tableName, columns, e.config.StatementSize)
		if err := fw.WriteFooter(); err != nil {
			return errors.Wrap(err, "failed to render footer")
		}
		fw.Release()
		footer = fb.Bytes()
	}
	if compressed {
		if _, err := shared.Write(header.Bytes()); err != nil {
			return errors.Wrap(err, "failed to write header")
		}
		for i, tempFile := range tempFiles {
			common.Logger.Info("shard merge begin", "shard", i)
			shardFile, err := os.Open(tempFile)
			if err != nil {
				return errors.Wrapf(err, "failed to open shard %d file", i)
			}
			// bufio.ReadFrom reads straight into the 256 KiB buffer and flushes
			// on exact buffer boundaries; writerOnly above keeps it from
			// delegating to the codec's ReaderFrom.
			copied, err := shared.ReadFrom(shardFile)
			if err != nil {
				shardFile.Close()
				return errors.Wrapf(err, "failed to copy shard %d to sum", i)
			}
			if cerr := shardFile.Close(); cerr != nil {
				return errors.Wrapf(cerr, "failed to close shard %d file", i)
			}
			common.Logger.Info("shard merge done", "shard", i, "bytes", copied)
		}
		if len(footer) > 0 {
			if _, err := shared.Write(footer); err != nil {
				return errors.Wrap(err, "failed to write footer")
			}
		}
		// Drain the shared buffer into the compressor: bytes reach `out` in the
		// same 256 KiB chunks the single-threaded writer produces.
		if err := shared.Flush(); err != nil {
			return errors.Wrap(err, "failed to flush merge buffer")
		}
	} else if err := e.mergeShardsParallel(outputFile, tempFiles, header.Bytes(), footer); err != nil {
		return err
	}

	// Flush the compression epilogue and close the file BEFORE the rename: on
	// Windows a rename over an open destination fails, and every byte (including
	// the frame trailer) must be on disk before the file takes the final name.
	if err := closeCompressor(); err != nil {
		return err
	}
	if err := outputFile.Close(); err != nil {
		return errors.Wrap(err, "failed to close sum file")
	}
	if err := os.Rename(sumFile, e.config.Output); err != nil {
		return errors.Wrap(err, "failed to rename sum file to output")
	}
	committed = true
	return nil
}

// mergeReadBufferSize is the per-worker copy buffer for the parallel
// uncompressed merge. Independent workers each allocate one, so memory scales
// with the merge worker count (at most --threads), not with shard count.
const mergeReadBufferSize = 1024 * 1024

// errMergeAborted tells a merge worker that another worker already failed and
// its own copy was cut short on purpose; the first error is the one reported.
var errMergeAborted = errors.New("merge aborted")

// mergeShardsParallel writes header, every shard body in shard order, and
// footer into out for an UNCOMPRESSED dump. Shard sizes are known before any
// byte moves, so each shard's destination offset is fixed up front and workers
// copy different shards into disjoint ranges with WriteAt at the same time.
// Bytes are never transformed, so the assembled file is byte-identical to the
// serial header + shard0 + shard1 + ... + footer concatenation. Concurrency is
// bounded by --threads, the same knob that drove the parallel export.
func (e *Exporter) mergeShardsParallel(out *os.File, tempFiles []string, header, footer []byte) error {
	sizes := make([]int64, len(tempFiles))
	total := int64(len(header))
	for i, f := range tempFiles {
		fi, err := os.Stat(f)
		if err != nil {
			return errors.Wrapf(err, "failed to open shard %d file", i)
		}
		sizes[i] = fi.Size()
		total += sizes[i]
	}

	offsets := make([]int64, len(tempFiles))
	off := int64(len(header))
	for i := range tempFiles {
		offsets[i] = off
		off += sizes[i]
	}
	footerOff := off

	// Size the output up front: bytes land via WriteAt at arbitrary offsets, so
	// a trailing empty shard or empty footer would otherwise leave the file
	// short. The deferred cleanup in mergeShardsToSum removes the whole .sum
	// file on any error, so a partial file never takes the final name.
	if err := out.Truncate(footerOff + int64(len(footer))); err != nil {
		return errors.Wrap(err, "failed to size sum file")
	}
	if len(header) > 0 {
		if _, err := out.WriteAt(header, 0); err != nil {
			return errors.Wrap(err, "failed to write header")
		}
	}

	workers := e.config.Threads
	if workers < 1 {
		workers = 1
	}
	if workers > len(tempFiles) {
		workers = len(tempFiles)
	}

	jobs := make(chan int)
	stop := make(chan struct{})
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	fail := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			close(stop)
		})
	}

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, mergeReadBufferSize)
			for idx := range jobs {
				select {
				case <-stop:
					return
				default:
				}
				common.Logger.Info("shard merge begin", "shard", idx)
				shardFile, err := os.Open(tempFiles[idx])
				if err != nil {
					fail(errors.Wrapf(err, "failed to open shard %d file", idx))
					return
				}
				copied, err := copyShardAt(out, shardFile, offsets[idx], buf, stop)
				if err != nil {
					shardFile.Close()
					if err != errMergeAborted {
						fail(errors.Wrapf(err, "failed to copy shard %d to sum", idx))
					}
					return
				}
				if cerr := shardFile.Close(); cerr != nil {
					fail(errors.Wrapf(cerr, "failed to close shard %d file", idx))
					return
				}
				if copied != sizes[idx] {
					fail(errors.Errorf("shard %d changed while merging: copied %d of %d bytes", idx, copied, sizes[idx]))
					return
				}
				common.Logger.Info("shard merge done", "shard", idx, "bytes", copied)
			}
		}()
	}

feed:
	for i := range tempFiles {
		select {
		case <-stop:
			break feed
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	if len(footer) > 0 {
		if _, err := out.WriteAt(footer, footerOff); err != nil {
			return errors.Wrap(err, "failed to write footer")
		}
	}
	return nil
}

// copyShardAt copies src into dst starting at offset, checking stop between
// chunks so a failure in another worker aborts promptly. It deliberately does
// not use io.Copy: src and dst are *os.File, so io.Copy would take the
// copy_file_range path, which measured ~30x slower than a plain read/write loop
// on overlayfs while offering no benefit here.
func copyShardAt(dst *os.File, src *os.File, offset int64, buf []byte, stop <-chan struct{}) (int64, error) {
	var total int64
	for {
		select {
		case <-stop:
			return total, errMergeAborted
		default:
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, writeErr := dst.WriteAt(buf[:n], offset+total); writeErr != nil {
				return total, writeErr
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

// writerOnly hides extra interfaces (notably io.ReaderFrom) from bufio.Writer.
// bufio's ReadFrom delegates to the underlying writer when that writer
// implements ReaderFrom and the buffer is empty; hiding it keeps the 256 KiB
// read/flush boundary under bufio's control.
type writerOnly struct{ io.Writer }

// shardBlockSize is the buffer size mergeShardsToSum uses to copy each shard
// into the single compression frame. It matches the 256 KiB bufio the DEL/SQL
// row writers use (both serial and parallel), which is what makes a compressed
// parallel dump byte-identical to a single-threaded one.
const shardBlockSize = 256 * 1024

// Writer interface for different export formats
type Writer interface {
	WriteHeader(columns []string) error
	WriteRow(values []interface{}) error
	WriteRawRow(values []sql.RawBytes) error
	WriteFooter() error
}
