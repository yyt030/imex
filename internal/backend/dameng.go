package backend

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"

	_ "gitee.com/chunanyong/dm"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// damengBackend drives Dameng DM8 in Oracle-compatible mode over the Dameng Go
// driver. Only Oracle mode is in scope: the driver is opened with
// compatibleMode=oracle and the catalogue queries read the Oracle-mode system
// views (SYS.DBA_*). Placeholders are positional `?` as requested.
type damengBackend struct{}

func (damengBackend) Engine() Engine { return EngineDM }

// Open builds the Dameng DSN and returns an unopened *sql.DB. The DSN always
// requests Oracle-compatible mode and binds --database as the initial schema.
//
// With no --session-var the plain sql.Open("dm", dsn) path is byte-for-byte
// what it always was: not one byte of the DSN, the config record or the error
// text changes. With session variables the DM driver's Connector is decorated
// (see dameng_sessionvar.go) so every NEW physical connection replays them as
// ALTER SESSION SET '<name>' = <value>. Open stays lazy on both paths, so
// PingWithRetry remains the single place a connect failure is decided.
func (damengBackend) Open(cfg *config.Config) (*sql.DB, error) {
	dsn, err := buildDamengDSN(cfg)
	if err != nil {
		return nil, err
	}
	// The DSN names a dialer that keeps the login handshake bounded; it has to
	// be registered before the first connection is opened. See dameng_dial.go.
	if cfg.ConnectTimeout > 0 {
		registerDamengDial(cfg)
	}
	if len(cfg.Vars) > 0 {
		return openDamengSessionVarDB(dsn, cfg.Vars)
	}
	return sql.Open("dm", dsn)
}

// IsReservedConnParam reports DSN parameter names that the driver or this tool
// owns. A --session-var of one of them is rejected before any connection is
// built, because the DM driver would read it as a connection setting instead
// of a session parameter.
func (damengBackend) IsReservedConnParam(name string) bool {
	return reservedDamengDSNParams[name]
}

// QuoteIdent double-quotes one identifier. Unquoted identifiers are folded to
// upper case by the server, so preserving the original case requires quotes;
// internal double quotes are doubled.
func (damengBackend) QuoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// ValueGroups renders `?` placeholders the same way MySQL does: positional and
// repeated per row.
func (damengBackend) ValueGroups(rowCount, ncols int) string {
	if rowCount <= 0 || ncols <= 0 {
		return ""
	}
	group := "(" + strings.TrimSuffix(strings.Repeat("?,", ncols), ",") + ")"
	return group + strings.Repeat(","+group, rowCount-1)
}

// PlaceholderList renders a flat list of `?` markers.
func (damengBackend) PlaceholderList(start, count int) string {
	_ = start // positional `?` markers do not carry an ordinal.
	if count <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

// BatchRowCap mirrors MySQL: a prepared-statement parameter count is encoded as
// an unsigned 16-bit integer, so the practical ceiling is 65535 placeholders.
func (damengBackend) BatchRowCap(ncols int) (int, int) {
	if ncols <= 0 {
		return 0, damengMaxParams
	}
	rows := damengMaxParams / ncols
	if rows < 1 {
		rows = 1
	}
	return rows, damengMaxParams
}

// BatchWords names Dameng-specific ceilings. There is no exact equivalent of
// MySQL's max_allowed_packet in Oracle-mode DM, so the byte budget uses a
// conservative fallback and the wording says so.
func (damengBackend) BatchWords() BatchWords {
	return BatchWords{
		PacketCap:      "dm_packet_ceiling_fallback",
		DriverCap:      "dm_packet_ceiling_fallback",
		PacketUnknown:  "could not read a Dameng packet ceiling, assuming conservative 4 MiB batch limit",
		DriverOver:     "--statement-size is above the Dameng conservative byte ceiling, the server may reject a statement that large",
		BatchSizeClamp: "lowering --batch-size to stay under the Dameng placeholder limit",
	}
}

// UpsertSuffix is not implemented for the first cut: --mode insert_update is
// refused at the CLI, and library callers that bypass the refusal get an error.
func (damengBackend) UpsertSuffix(string, []string, []string) (string, string, error) {
	return "", "", errors.New("Dameng backend does not implement upsert in this MVP")
}

// UpsertNeedsTarget is false here only because the suffix is never built.
func (damengBackend) UpsertNeedsTarget() bool { return false }

// FKCheckToggle returns empty strings: Oracle-mode DM has no session switch
// that disables referential integrity for the current session.
func (damengBackend) FKCheckToggle() (off, on string) { return "", "" }

// ReplaceIntoVerb is empty: Dameng in Oracle-compatible mode has no REPLACE
// INTO, so --mode replace clears the table with DELETE and then inserts.
func (damengBackend) ReplaceIntoVerb() string { return "" }

// SnapshotSteps opens a serializable transaction. Oracle-mode DM understands
// SET TRANSACTION ISOLATION LEVEL SERIALIZABLE as the transaction starter.
func (damengBackend) SnapshotSteps() []SnapshotStep {
	return []SnapshotStep{
		{SQL: "SET TRANSACTION ISOLATION LEVEL SERIALIZABLE", Warn: "failed to set serializable isolation"},
	}
}

// MaxConnectionsSQL reads MAX_SESSIONS from the DM instance parameters view.
func (damengBackend) MaxConnectionsSQL() string {
	return "SELECT PARA_VALUE FROM V$DM_INI WHERE PARA_NAME = 'MAX_SESSIONS'"
}

// damengPacketCeilingFallback is the assumed server statement size limit when
// the engine cannot read a tunable ceiling. It is deliberately conservative.
const damengPacketCeilingFallback int64 = 4 << 20

// damengMaxParams is the same placeholder ceiling MySQL and PostgreSQL share:
// the frontend protocol encodes the parameter count in 16 bits.
const damengMaxParams = 65535

func (damengBackend) PacketCeiling(context.Context, *sql.DB) (int64, error) {
	return damengPacketCeilingFallback, nil
}

func (damengBackend) DriverStatementCap() int64 { return damengPacketCeilingFallback }

func (damengBackend) TableExistsSQL() string {
	return "SELECT COUNT(*) FROM SYS.DBA_TABLES WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ?"
}

func (b damengBackend) TargetColumnCheckSQL(n int) string {
	return "SELECT COLUMN_NAME FROM SYS.DBA_TAB_COLUMNS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ? AND UPPER(COLUMN_NAME) IN (" + b.PlaceholderList(1, n) + ")"
}

func (damengBackend) ColumnListSQL() string {
	return "SELECT UPPER(COLUMN_NAME) FROM SYS.DBA_TAB_COLUMNS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ?"
}

func (b damengBackend) ColumnTypesSQL(n int) string {
	return "SELECT COLUMN_NAME, DATA_TYPE FROM SYS.DBA_TAB_COLUMNS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ? AND UPPER(COLUMN_NAME) IN (" + b.PlaceholderList(1, n) + ")"
}

// GeneratedColumnsSQL returns a query that always produces zero rows: DM
// Oracle mode has no generated-column concept that maps cleanly to MySQL's
// EXTRA='VIRTUAL GENERATED' marker. The statement shape still binds owner and
// table.
func (damengBackend) GeneratedColumnsSQL() string {
	return "SELECT COLUMN_NAME FROM SYS.DBA_TAB_COLUMNS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ? AND 1 = 0"
}

func (damengBackend) UniqueKeyColumnsSQL() string {
	return "SELECT COUNT(DISTINCT CONSTRAINT_NAME) FROM SYS.DBA_CONSTRAINTS WHERE UPPER(OWNER) = UPPER(?) AND TABLE_NAME = ? AND CONSTRAINT_TYPE IN ('P','U')"
}

func (damengBackend) UniqueKeyIndexColumnsSQL() string {
	return `SELECT con.CONSTRAINT_NAME,
       CASE con.CONSTRAINT_TYPE WHEN 'P' THEN 1 ELSE 0 END,
       col.COLUMN_NAME
FROM SYS.DBA_CONSTRAINTS con
JOIN SYS.DBA_CONS_COLUMNS col ON con.OWNER = col.OWNER AND con.CONSTRAINT_NAME = col.CONSTRAINT_NAME
WHERE UPPER(con.OWNER) = UPPER(?) AND con.TABLE_NAME = ? AND con.CONSTRAINT_TYPE IN ('P','U')
ORDER BY CASE con.CONSTRAINT_TYPE WHEN 'P' THEN 0 ELSE 1 END, con.CONSTRAINT_NAME, col.POSITION`
}

func (b damengBackend) ColumnKinds(colTypes []*sql.ColumnType) []common.ColumnKind {
	kinds := make([]common.ColumnKind, len(colTypes))
	for i, ct := range colTypes {
		kinds[i] = b.MetadataKind(ct.DatabaseTypeName())
	}
	return kinds
}

func (b damengBackend) BinaryFlags(colTypes []*sql.ColumnType) []bool {
	flags := make([]bool, len(colTypes))
	for i, ct := range colTypes {
		flags[i] = b.MetadataBinary(ct.DatabaseTypeName())
	}
	return flags
}

// BooleanFlags marks Dameng's native BOOLEAN columns so the SQL writer spells
// them in the active --sql-dialect's boolean literal (true/false for PostgreSQL,
// 1/0 for MySQL and Dameng). Without the mark the dump carries the driver's
// one-digit text as a QUOTED STRING ('1'/'0') in every dialect — non-canonical
// and inconsistent with how a PostgreSQL BOOLEAN source renders under the same
// dialect. It only loads because each target happens to coerce the string; the
// writer must still emit the canonical token. Dameng's BOOLEAN is an unambiguous
// catalog type, so flagging it cannot misread an integer the way MySQL's
// tinyint(1) can; BIT is deliberately not marked (see isDamengBooleanType).
func (b damengBackend) BooleanFlags(colTypes []*sql.ColumnType) []bool {
	flags := make([]bool, len(colTypes))
	for i, ct := range colTypes {
		flags[i] = isDamengBooleanType(ct.DatabaseTypeName())
	}
	return flags
}

func (damengBackend) MetadataKind(dataType string) common.ColumnKind {
	return classifyDamengType(dataType)
}

func (damengBackend) MetadataBinary(dataType string) bool {
	return isDamengBinaryType(dataType)
}

func (damengBackend) DefaultPort() int { return 5236 }

// HexBlobMandatory is true: Oracle-mode DM rejects a NUL byte inside a text
// value the way PostgreSQL does, so binary columns must leave as 0x hex.
func (damengBackend) HexBlobMandatory() bool { return true }

func (damengBackend) BinaryNullAsBytes() bool { return false }

// KnownCharset reuses the MySQL charset vocabulary. The file encoding decision
// lives in the tool, and the driver does not expose a per-connection charset
// parameter that this backend sets.
func (damengBackend) KnownCharset(name string) bool {
	return mysqlCharsets[mysqlCharsetName(name)]
}

// ValidateCharset resolves every name the vocabulary accepts; the driver will
// report an invalid name at connect time.
func (damengBackend) ValidateCharset(string) error { return nil }

// CellFixups re-renders the values the DM driver hands back as Go types whose
// database/sql text is not what a dump should carry: every date/time type comes
// as a time.Time (RFC3339Nano: an ISO "T", a zone offset, nanoseconds no
// Oracle-mode literal uses) and BOOLEAN comes as a Go bool ("true"). The
// per-type layouts and the boolean normalisation live in the one Dameng type
// table (types_dameng.go) that also answers ColumnKind and binary questions, so
// a name cannot be classified without being rewritten.
func (damengBackend) CellFixups(colTypes []*sql.ColumnType) []func([]byte) []byte {
	fixups := make([]func([]byte) []byte, len(colTypes))
	for i, ct := range colTypes {
		fixups[i] = damengCellFixup(ct.DatabaseTypeName())
	}
	return fixups
}

// BindFixups answers per target column how an imported value has to reach the
// driver. The classification and the measured numbers are in bind_dameng.go and
// the single Dameng type table it reads (types_dameng.go), which is the same
// table that answers ColumnKind and the binary question, so a type cannot be
// known to the dump and unknown to the import.
func (damengBackend) BindFixups(dataTypes []string) []func(interface{}) interface{} {
	fixups := make([]func(interface{}) interface{}, len(dataTypes))
	for i, dt := range dataTypes {
		fixups[i] = damengBindFixup(dt)
	}
	return fixups
}

// buildDamengDSN renders a dm:// DSN with Oracle-compatible mode always on.
//
// The userinfo goes out verbatim, with no percent-encoding, because that is the
// only form the Dameng driver can read back. Its parser (n.go `parseDSN` in
// gitee.com/chunanyong/dm) splits the string by hand — the query at the last
// '?', the userinfo at the last '@', user from password at the first ':' — and
// never URL-decodes what it finds, even though the driver's own `BuildDSN`
// escapes. An encoded `#` therefore reaches the server as the three characters
// `%23` and every login answers Error -2501. The query part keeps its encoding:
// there the driver does split on '&' and '=', so an unescaped value would
// change the parameter set.
//
// One password shape this form cannot express is a literal '?', which would move
// the query boundary — the driver has no escape for it either, so such a
// password is unrepresentable in any dm:// DSN.
func buildDamengDSN(c *config.Config) (string, error) {
	if strings.TrimSpace(c.User) == "" {
		return "", errors.New("--user is required for --engine dm")
	}
	q := url.Values{}
	q.Set("compatibleMode", "oracle")
	if c.Database != "" {
		q.Set("schema", c.Database)
	}
	if c.ConnectTimeout > 0 {
		// connectTimeout (milliseconds) is NOT a dial deadline in this driver:
		// v1.8.23 only appends it to a server-facing "?timeout=" string
		// (n.go:810). The driver's one and only TCP deadline is socketTimeout
		// (SECONDS), handed to net.DialTimeout in a.go:50 -- and it is used for
		// nothing else in the whole driver (no SetReadDeadline anywhere).
		//
		// So --connect-timeout has to drive socketTimeout: with the old binding
		// to --socket-read-timeout (default 5m) an unreachable or half-open DM
		// host stalled the TCP dial for five minutes with no output, while the
		// operator's --connect-timeout had no effect at all. Per-read timeouts
		// are enforced on the Go side by the cancellable context passed to the
		// ping and query calls instead.
		q.Set("connectTimeout", strconv.FormatInt(c.ConnectTimeout.Milliseconds(), 10))
		secs := int64((c.ConnectTimeout + time.Second - 1) / time.Second)
		q.Set("socketTimeout", strconv.FormatInt(secs, 10))
		// dameng_dial.go registers a dialer under this name whose net.Conn puts
		// an absolute deadline on the login handshake. Without it this driver
		// has no deadline at all after the TCP dial succeeds.
		q.Set("dialName", damengDialName(c))
	}
	return "dm://" + c.User + ":" + c.Password + "@" +
		fmt.Sprintf("%s:%d", c.Host, c.Port) + "?" + q.Encode(), nil
}
