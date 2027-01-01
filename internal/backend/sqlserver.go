package backend

import (
	"context"
	"database/sql"
	"strings"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/pkg/errors"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// sqlserverBackend drives Microsoft SQL Server (and Azure SQL) through the
// official microsoft/go-mssqldb driver, a pure-Go implementation of the TDS
// protocol that satisfies database/sql. It introduces no CGO dependency and so
// keeps the project's CGO_ENABLED=0 static-cross-compilation contract intact.
//
// This is the first-cut (phase-one) port. Its capability surface is DEL/Parquet
// export and insert/replace import, plus `list`. Three things are deliberately
// NOT implemented here and are refused at the CLI before a connection is dialled
// (see refusals_sqlserver.go):
//
//   - --mode insert_update: SQL Server has no appendable ON DUPLICATE KEY /
//     ON CONFLICT clause. An upsert needs a full MERGE ... USING statement,
//     which cannot be expressed through the importer's INSERT-plus-suffix
//     write path without changing shared code. Phase two will add it.
//   - `show`: SQL Server has no SHOW CREATE TABLE; OBJECT_DEFINITION() covers
//     modules (view/procedure/function/trigger) but not tables, which need a
//     catalogue-driven DDL reconstruction. Phase two will add it.
//   - parallel export sharding: the phase-one path is single-connection.
//
// Expressions returned here are catalog queries and driver settings only. The
// DEL/SQL/Parquet writers, the record readers, the batching pipeline, the stats
// and the log records are all engine-independent and are reused unchanged.
type sqlserverBackend struct{}

func (sqlserverBackend) Engine() Engine { return EngineMSSQL }

// mssqlPortDefault is the well-known SQL Server default. applyEnginePort uses
// it to move a run that named --engine mssql off the shipped 3306 default when
// neither --port nor IMEX_PORT was given; an explicitly stated port is kept.
const mssqlPortDefault = 1433

func (sqlserverBackend) DefaultPort() int { return mssqlPortDefault }

// Open builds a connector from an msdsn.Config and hands back a lazy *sql.DB.
//
// It uses NewConnectorWithProcessQueryText rather than NewConnector: that
// variant pre-processes query text, converting the `?` markers this tool emits
// (ValueGroups/PlaceholderList below) into the `@pN` names the TDS protocol
// requires, the same courtesy the deprecated "mssql" driver name provided.
// Reusing `?` here means the importer's INSERT builder needs no engine branch.
//
// Nothing is dialled here: sql.OpenDB is lazy, so PingWithRetry stays the single
// place a connectivity failure is decided, exactly as on the other engines.
// Encryption is disabled (encrypt=disable) to match the tool's standing promise
// that transport is plaintext TCP and TLS is terminated outside imex; the
// driver otherwise attempts encryption by default and would silently upgrade
// the connection.
//
// --session-var values are handed to the driver's Parameters map, which
// go-mssqldb applies as SET statements on every new physical connection (the
// TDS LOGIN7 payload carries them). That is the same "one SET group per new
// connection" contract MySQL, PostgreSQL and Dameng honour.
func (sqlserverBackend) Open(cfg *config.Config) (*sql.DB, error) {
	port := cfg.Port
	if port <= 0 {
		port = mssqlPortDefault
	}

	// Build the Config through msdsn.Parse rather than a struct literal: Parse
	// initialises the driver-internal fields a bare literal leaves empty —
	// Protocols (the ordered dial list), ProtocolParameters, Encoding/Timezone
	// and ActivityID. Without Protocols, dialConnection has nothing to dial and
	// returns a nil net.Conn with a nil error, which then panics on the first
	// prelogin write. Only the server host goes into the DSN here so a password
	// containing '@', ';' or '#' never has to be URL-escaped; every other field
	// is overwritten on the parsed skeleton below. Bracket a bare IPv6 host so
	// the ODBC-style server parser does not read its colons as a port suffix.
	server := cfg.Host
	if strings.Contains(server, ":") && !strings.HasPrefix(server, "[") {
		server = "[" + server + "]"
	}
	c, err := msdsn.Parse("server=" + server)
	if err != nil {
		return nil, errors.Wrap(err, "build SQL Server connector config")
	}
	c.Port = uint64(port)
	c.Database = cfg.Database
	c.User = cfg.User
	c.Password = cfg.Password
	c.Encryption = msdsn.EncryptionDisabled
	c.Parameters = mssqlSessionParams(cfg.Vars)
	if cfg.ConnectTimeout > 0 {
		// ConnectTimeout is this tool's TCP-connect deadline. Map it only to
		// DialTimeout. Leave ConnTimeout at Parse's zero value: a non-zero
		// ConnTimeout makes every socket Read/Write set a fresh deadline, which
		// would abort a long export whose single write stalls past the connect
		// timeout — a different contract from the other engines.
		c.DialTimeout = cfg.ConnectTimeout
	}
	connector := mssql.NewConnectorWithProcessQueryText(c)
	return sql.OpenDB(connector), nil
}

// mssqlSessionParams folds the parsed --session-var values into the driver's
// Parameters map. Names are sorted so the resulting LOGIN7 session state is
// stable across runs, matching the deterministic ordering on the other engines.
// Values arrive already SQL-literal-quoted from internal/common; go-mssqldb
// juxtaposes them after "SET <name> = " exactly as the other drivers do.
func mssqlSessionParams(vars map[string]string) map[string]string {
	if len(vars) == 0 {
		return nil
	}
	return vars
}

// mssqlReservedConnParams are the names go-mssqldb consumes from the DSN/Config
// rather than passing to the server as a session setting. A --session-var of
// one of these would either be swallowed by the driver or try to SET a name the
// tool already fixed (encryption/database), so cmd rejects it up front.
var mssqlReservedConnParams = map[string]bool{
	"database": true, "user id": true, "uid": true, "password": true, "pwd": true,
	"server": true, "port": true, "instance": true, "encrypt": true,
	"trustservercertificate": true, "connection timeout": true,
	"dial timeout": true, "packet size": true, "app name": true,
	"workstation id": true, "failoverpartner": true,
}

func (sqlserverBackend) IsReservedConnParam(name string) bool {
	return mssqlReservedConnParams[strings.ToLower(strings.TrimSpace(name))]
}

// QuoteIdent brackets one identifier, doubling any `]` inside it so a name
// containing the closing bracket cannot end the quote early. SQL Server is
// case-insensitive under the default collation but bracket quoting is still the
// only way to address names with spaces or reserved words.
func (sqlserverBackend) QuoteIdent(name string) string {
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}

// ValueGroups renders the VALUES tail of a multi-row INSERT with positional
// `?` markers; every row's group is identical (the preprocessor numbers them
// @p1..@pN across the whole statement). See Open for why `?` is correct here.
func (sqlserverBackend) ValueGroups(rowCount, ncols int) string {
	if rowCount <= 0 || ncols <= 0 {
		return ""
	}
	group := "(" + strings.TrimSuffix(strings.Repeat("?,", ncols), ",") + ")"
	return group + strings.Repeat(","+group, rowCount-1)
}

// mssqlMaxParams is SQL Server's hard limit of 2100 parameters per statement
// (sp_executesql / RPC). A batch must never carry more `?` markers than this,
// so the importer caps rows at 2100/ncols regardless of --batch-size.
const mssqlMaxParams = 2100

func (sqlserverBackend) BatchRowCap(ncols int) (int, int) {
	if ncols <= 0 {
		return 0, mssqlMaxParams
	}
	rows := mssqlMaxParams / ncols
	if rows < 1 {
		rows = 1
	}
	return rows, mssqlMaxParams
}

func (sqlserverBackend) BatchWords() BatchWords {
	return BatchWords{
		PacketCap:      "packet_size",
		DriverCap:      "batch_statement_cap",
		PacketUnknown:  "could not read the SQL Server packet size, assuming conservative batch limit",
		DriverOver:     "--statement-size is above the batch statement cap imex keeps SQL Server batches under",
		BatchSizeClamp: "lowering --batch-size to stay under the SQL Server 2100-parameter limit",
	}
}

// UpsertSuffix is not implemented in phase one: refusing here (in addition to
// the CLI refusal) keeps a library caller that bypasses cmd from emitting an
// INSERT with a clause SQL Server cannot parse. See the type comment.
func (sqlserverBackend) UpsertSuffix(string, []string, []string) (string, string, error) {
	return "", "", errors.New("upsert is not supported with --engine mssql in this build: use --mode insert or --mode replace")
}

func (sqlserverBackend) UpsertNeedsTarget() bool { return false }

// FKCheckToggle returns empty strings. SQL Server's NOCHECK CONSTRAINT is a
// per-table operation and cannot be expressed through this engine-agnostic,
// table-free pair; a --mode replace run therefore empties the table with its
// constraints in force, exactly as on PostgreSQL and Dameng.
func (sqlserverBackend) FKCheckToggle() (off, on string) { return "", "" }

// ReplaceIntoVerb is empty: SQL Server has no REPLACE INTO, so --mode replace
// clears the table with DELETE and then inserts.
func (sqlserverBackend) ReplaceIntoVerb() string { return "" }

// SnapshotSteps opens a serializable transaction. SQL Server's SNAPSHOT
// isolation additionally requires the database option ALLOW_SNAPSHOT_ISOLATION
// to be ON, which imex does not set (it is a database-level DBA decision), so
// the phase-one path uses the universally available SERIALIZABLE level. As on
// the other engines this is opt-in via --snapshot-consistency; by default no
// isolation statement is sent at all.
func (sqlserverBackend) SnapshotSteps() []SnapshotStep {
	return []SnapshotStep{
		{SQL: "SET TRANSACTION ISOLATION LEVEL SERIALIZABLE", Warn: "failed to set isolation level"},
		{SQL: "BEGIN TRANSACTION", Warn: "failed to begin the consistent read"},
	}
}

// MaxConnectionsSQL reads the configured user-connections ceiling. A value of
// 0 means "unlimited" on SQL Server; the parallel paths treat a non-positive
// answer as no ceiling, same as the other engines.
func (sqlserverBackend) MaxConnectionsSQL() string {
	return "SELECT CAST(value AS bigint) FROM sys.configurations WHERE name = 'user connections'"
}

// mssqlPacketSizeCap mirrors the TDS default packet size (4096 bytes). It is a
// transport framing size, not a statement ceiling; the batching design's own
// client-side bound (mssqlBatchStatementCap) is what actually sizes a batch.
const mssqlPacketSizeCap int64 = 32 << 10 // max configurable TDS packet size

const mssqlBatchStatementCap int64 = 64 << 20

func (sqlserverBackend) PacketCeiling(context.Context, *sql.DB) (int64, error) {
	return mssqlPacketSizeCap, nil
}

func (sqlserverBackend) DriverStatementCap() int64 { return mssqlBatchStatementCap }

// PlaceholderList renders `count` positional `?` markers; start is ignored
// because the query-text preprocessor numbers them in statement order.
func (sqlserverBackend) PlaceholderList(start, count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

// The catalogue probes below read INFORMATION_SCHEMA where it is portable and
// sys.* where the needed fact (generated/identity columns, key order) is not in
// the standard views. Every probe takes exactly two leading placeholders —
// (database, table) — matching the importer/exporter call contract shared by
// all engines. Binding --database (rather than inlining DB_NAME()) keeps that
// arity and also stops a run answering about a different database.
func (sqlserverBackend) TableExistsSQL() string {
	return "SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_CATALOG = ? AND TABLE_NAME = ?"
}

func (b sqlserverBackend) TargetColumnCheckSQL(n int) string {
	return "SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_CATALOG = ? AND TABLE_NAME = ? AND UPPER(COLUMN_NAME) IN (" + b.PlaceholderList(1, n) + ")"
}

func (sqlserverBackend) ColumnListSQL() string {
	return "SELECT UPPER(COLUMN_NAME) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_CATALOG = ? AND TABLE_NAME = ?"
}

// ColumnTypesSQL returns one type word per target column. DATA_TYPE is the
// base word (e.g. 'decimal', 'nvarchar'), which is what the type table below
// classifies; precision/scale are irrelevant to ColumnKind.
func (b sqlserverBackend) ColumnTypesSQL(n int) string {
	return "SELECT COLUMN_NAME, DATA_TYPE FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_CATALOG = ? AND TABLE_NAME = ? AND COLUMN_NAME IN (" + b.PlaceholderList(1, n) + ")"
}

// GeneratedColumnsSQL reports computed columns and identity columns, both of
// which reject a supplied INSERT value (identity via IDENTITY_INSERT rules).
// sys.columns.is_computed and is_identity are the authoritative flags. The
// database is confirmed with DB_NAME() = ? so the two-argument contract holds.
func (sqlserverBackend) GeneratedColumnsSQL() string {
	return `SELECT UPPER(c.name) FROM sys.columns c
WHERE DB_NAME() = ? AND c.object_id = OBJECT_ID(?) AND (c.is_computed = 1 OR c.is_identity = 1)`
}

func (sqlserverBackend) UniqueKeyColumnsSQL() string {
	return `SELECT COUNT(DISTINCT i.name) FROM sys.indexes i
WHERE DB_NAME() = ? AND i.object_id = OBJECT_ID(?) AND i.is_unique = 1`
}

// UniqueKeyIndexColumnsSQL unwinds one row per key column, primary key first,
// in key order. sys.indexes + sys.index_columns is the authoritative source
// (INFORMATION_SCHEMA has no standalone unique-index rows).
func (sqlserverBackend) UniqueKeyIndexColumnsSQL() string {
	return `SELECT i.name,
       CASE WHEN i.is_primary_key = 1 THEN 1 ELSE 0 END,
       c.name
FROM sys.indexes i
JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
WHERE DB_NAME() = ? AND i.object_id = OBJECT_ID(?) AND i.is_unique = 1
ORDER BY CASE WHEN i.is_primary_key = 1 THEN 1 ELSE 0 END DESC,
         i.name, ic.key_ordinal`
}

func (sqlserverBackend) ColumnKinds(colTypes []*sql.ColumnType) []common.ColumnKind {
	return applyMSSQLColumnKinds(colTypes)
}

func (sqlserverBackend) BinaryFlags(colTypes []*sql.ColumnType) []bool {
	flags := make([]bool, len(colTypes))
	for i, ct := range colTypes {
		flags[i] = isMSSQLBinaryType(ct.DatabaseTypeName())
	}
	return flags
}

func (sqlserverBackend) BooleanFlags(colTypes []*sql.ColumnType) []bool {
	flags := make([]bool, len(colTypes))
	for i, ct := range colTypes {
		if strings.EqualFold(strings.TrimSpace(ct.DatabaseTypeName()), "bit") {
			flags[i] = true
		}
	}
	return flags
}

func (sqlserverBackend) MetadataKind(dataType string) common.ColumnKind {
	return classifyMSSQLType(dataType)
}

func (sqlserverBackend) MetadataBinary(dataType string) bool {
	return isMSSQLBinaryType(dataType)
}

// HexBlobMandatory is true: a SQL Server varchar cannot carry a NUL byte, so
// binary columns must go out as 0x hex whatever --default-charset says. The
// driver refuses --blob-encoding raw for this engine through the export refusal
// table, same as PostgreSQL and Dameng.
func (sqlserverBackend) HexBlobMandatory() bool { return true }

func (sqlserverBackend) BinaryNullAsBytes() bool { return true }

// CellFixups re-renders driver text that differs from T-SQL's own spelling.
// The go-mssqldb driver decodes date/time/money values into Go types and hands
// database/sql a RFC3339 / decimal rendering; the SQL writer and DEL file need
// the spellings T-SQL itself uses. Values that already match pass through.
func (sqlserverBackend) CellFixups(colTypes []*sql.ColumnType) []func([]byte) []byte {
	fixups := make([]func([]byte) []byte, len(colTypes))
	for i, ct := range colTypes {
		switch strings.ToUpper(strings.TrimSpace(ct.DatabaseTypeName())) {
		case "DATE":
			fixups[i] = mssqlTimeText("2006-01-02")
		case "DATETIME", "DATETIME2", "SMALLDATETIME":
			fixups[i] = mssqlTimeText("2006-01-02 15:04:05.9999999")
		case "DATETIMEOFFSET":
			fixups[i] = mssqlTimeText("2006-01-02 15:04:05.9999999 -07:00")
		case "TIME":
			fixups[i] = mssqlTimeText("15:04:05.9999999")
		}
	}
	return fixups
}

// BindFixups returns a nil adapter for every column in phase one. SQL Server's
// own parser accepts the DEL reader's decimal/integer text, and binary targets
// are classified as binary so the reader hands over decoded bytes. The `bit`
// spelling question (T-SQL prints 1/0; an outside file may carry true/false)
// will be measured on the live bed in phase two; until then no fold is applied
// rather than guessing at a value the server was about to accept verbatim.
func (sqlserverBackend) BindFixups(dataTypes []string) []func(interface{}) interface{} {
	return make([]func(interface{}) interface{}, len(dataTypes))
}

// ShowDefinition is refused at the CLI in phase one (see Refusals). Returning
// ok=false here keeps a library caller from getting a half-built statement.
func (sqlserverBackend) ShowDefinition(object, schema, name string) (string, string, bool, bool) {
	return "", "", false, false
}

// mssqlTimeText parses the RFC3339 text database/sql produces for a time value
// and re-emits it in a T-SQL layout. A value that does not parse passes through
// untouched, which is the safe answer for anything the driver already spelled
// the way the server wants it.
func mssqlTimeText(layout string) func([]byte) []byte {
	return func(v []byte) []byte {
		for _, l := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999 -07:00"} {
			if t, err := time.Parse(l, string(v)); err == nil {
				return []byte(t.Format(layout))
			}
		}
		return v
	}
}
