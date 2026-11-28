package backend

import (
	"database/sql"
	"strings"

	"github.com/imex/internal/common"
)

// This file is the SQL Server half of the type vocabulary. It follows the same
// pattern as PostgreSQL: translate the engine's own type words into the MySQL
// spellings that classifyColumnKind/isBinaryTypeName already understand, so the
// single shared resolver in types.go stays the one place the ColumnKind
// arithmetic is defined. Both spellings reach here — the driver's
// DatabaseTypeName and INFORMATION_SCHEMA.DATA_TYPE — so each mapping accepts
// the forms go-mssqldb and the catalogue can report.

// mssqlTypesToMySQLVocabulary maps a SQL Server type name onto a word the shared
// classifier understands. An absent type classifies as KindUnknown, which means
// text passthrough — the safe answer for anything the tool does not know.
var mssqlTypesToMySQLVocabulary = map[string]string{
	// Exact numerics
	"BIGINT": "BIGINT", "INT": "INT", "SMALLINT": "SMALLINT", "TINYINT": "TINYINT",
	"BIT":     "TINYINT",
	"DECIMAL": "DECIMAL", "NUMERIC": "DECIMAL", "MONEY": "DECIMAL", "SMALLMONEY": "DECIMAL",
	// Approximate numerics
	"FLOAT": "DOUBLE", "REAL": "FLOAT",
	// Date and time
	"DATE": "DATE", "TIME": "TIME",
	"DATETIME": "DATETIME", "DATETIME2": "DATETIME", "SMALLDATETIME": "DATETIME",
	"DATETIMEOFFSET": "TIMESTAMP",
}

// classifyMSSQLType maps a SQL Server type name onto the tool's column kinds.
func classifyMSSQLType(name string) common.ColumnKind {
	up := strings.ToUpper(strings.TrimSpace(name))
	if mysqlName, ok := mssqlTypesToMySQLVocabulary[up]; ok {
		return classifyColumnKind(mysqlName)
	}
	return common.KindUnknown
}

// applyMSSQLColumnKinds derives ColumnKinds from driver column types.
func applyMSSQLColumnKinds(colTypes []*sql.ColumnType) []common.ColumnKind {
	kinds := make([]common.ColumnKind, len(colTypes))
	for i, ct := range colTypes {
		kinds[i] = classifyMSSQLType(ct.DatabaseTypeName())
	}
	return kinds
}

// mssqlBinaryTypes are the SQL Server types whose value is not printable text.
// These take the same path through the writers as a MySQL BLOB: BYTE_ARRAY in
// Parquet and the --blob-encoding hex rule in DEL and SQL.
//
// char/varchar/nchar/nvarchar and their MAX forms stay out: their driver text is
// valid Unicode and re-imports as itself. xml also stays out: its text is UTF-8.
// bit is deliberately NOT binary here — like PostgreSQL's bit, its text is the
// "true"/"false" the server itself prints and the form its input parser wants.
//
// uniqueidentifier IS binary here. go-mssqldb scans a GUID as its raw 16-byte
// TDS payload (little-endian first fields), not as the canonical text form, so
// treating it as text would emit invalid UTF-8 into DEL/Parquet and corrupt the
// value. Routing it through the hex-blob path preserves those 16 bytes exactly;
// on import the decoder hands the same 16 bytes back to writeGuidType, which
// with GuidConversion disabled writes them verbatim — a byte-faithful round trip.
var mssqlBinaryTypes = map[string]bool{
	"BINARY": true, "VARBINARY": true, "IMAGE": true,
	"TIMESTAMP": true, "ROWVERSION": true,
	"UNIQUEIDENTIFIER": true,
}

// isMSSQLBinaryType reports whether a SQL Server type name denotes binary
// content. A "(n)" / "(max)" length suffix is dropped first.
func isMSSQLBinaryType(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	if p := strings.IndexByte(up, '('); p >= 0 {
		up = strings.TrimSpace(up[:p])
	}
	return mssqlBinaryTypes[up]
}
