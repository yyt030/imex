package backend

import "github.com/imex/internal/config"

// SQL Server's phase-one option refusals. Each rule is an honest statement of
// what this cut does not do, reported at the CLI before a connection is dialled
// so the operator gets an exit-2 message in imex's own words (face ③) rather
// than a server syntax error. The reason always names the alternative.
//
// Phase two may relax the insert_update and show rows; until then a library
// caller that bypasses the CLI is also protected by the no-op UpsertSuffix and
// ShowDefinition implementations in sqlserver.go.
func (sqlserverBackend) Refusals(c Command) []Refusal {
	switch c {
	case CmdExport:
		return []Refusal{
			{
				Option:  static("--format sql"),
				Reason:  "SQL-format export is not supported with --engine mssql in this build; use --format del or --format parquet",
				Applies: func(o RunOptions) bool { return o.Format == "sql" },
			},
			{
				Option:  static("--blob-encoding raw"),
				Reason:  "a SQL Server server rejects a NUL inside any text value, so binary columns must go out as 0x hex; imex always does it on this engine",
				Applies: func(o RunOptions) bool { return o.NoHexBlob },
			},
			{
				Option:  static("--threads greater than 1"),
				Reason:  "parallel sharded export is not supported with --engine mssql in this build; use the default --threads 1",
				Applies: func(o RunOptions) bool { return o.Threads > 1 },
			},
		}
	case CmdImport:
		return []Refusal{
			{
				Option:  static("--format sql"),
				Reason:  "SQL-format import is not supported with --engine mssql in this build; use --format del or --format parquet",
				Applies: func(o RunOptions) bool { return o.Format == "sql" },
			},
			{
				Option:  static("--mode insert_update"),
				Reason:  "upsert is not supported with --engine mssql in this build: it needs a MERGE statement; use --mode insert or --mode truncate",
				Applies: func(o RunOptions) bool { return o.Mode == string(config.ImportModeInsertUpdate) },
			},
		}
	case CmdList:
		return []Refusal{
			{
				Option:  static("list events"),
				Reason:  "SQL Server has no event scheduler, so there is nothing to list; scheduled work lives in SQL Server Agent",
				Applies: func(o RunOptions) bool { return o.Object == "events" },
			},
			{
				Option:  static("list outlines"),
				Reason:  "SQL Server has no outline object; use Query Store forced plans or sp_create_plan_guide instead",
				Applies: func(o RunOptions) bool { return o.Object == "outlines" },
			},
		}
	case CmdShow:
		return []Refusal{
			{
				Option:  func(o RunOptions) string { return "show " + o.ShowKind },
				Reason:  "`show` is not supported with --engine mssql in this build; use SQL Server Management Studio or OBJECT_DEFINITION for module definitions",
				Applies: func(o RunOptions) bool { return true },
			},
		}
	}
	return nil
}

// ValidateCharset accepts every --default-charset name on this engine. SQL
// Server stores per-column collations rather than a single connection charset,
// so there is no connection-level encoding to validate against; the value still
// governs the DEL/SQL output file encoding as on MySQL. This mirrors Dameng's
// permissive answer rather than PostgreSQL's stricter client_encoding map.
func (sqlserverBackend) ValidateCharset(string) error { return nil }

func (sqlserverBackend) KnownCharset(string) bool { return true }
