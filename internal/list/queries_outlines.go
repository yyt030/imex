package list

import (
	"context"
	"database/sql"
	"io"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// BuildOutlineQuery returns the catalog query for `imex list outlines`.
//
// Outlines are not a uniform SQL object across engines. OceanBase 3.x exposes
// oceanbase.gv$outline (9 columns, no SQL_ID / OUTLINE_CONTENT / timestamps),
// while OceanBase 4.x switched to oceanbase.DBA_OB_OUTLINES at v4.0.0;
// GaussDB(DWS) stores plan-management outlines in dbms_om.sql_outline (keyed by
// sql_hash / plan_hash). The probe result is passed in by cmd because OceanBase
// and MySQL share the mysql backend and can only be told apart by SELECT VERSION().
//
// --database filters DATABASE_NAME on OceanBase; GaussDB(DWS)'s SQL_OUTLINE has
// no database column, so the connection's --database only selects the DSN there.
// --pattern filters the outline name on both engines.
func BuildOutlineQuery(e backend.Engine, cfg *config.ListConfig, flavor config.Flavor) (string, []any, []string, error) {
	switch {
	case e == backend.EngineGauss:
		var args []any
		cond := ""
		if cfg.Pattern != "" {
			args = append(args, cfg.Pattern)
			cond = " WHERE outline_name LIKE $1"
		}
		query := "SELECT outline_name, sql_hash, plan_hash, outline_version, create_time, outline" +
			" FROM dbms_om.sql_outline" + cond + " ORDER BY outline_name"
		return query, args, []string{
			"outline_name", "sql_hash", "plan_hash", "outline_version", "create_time", "outline",
		}, nil
	case e == backend.EngineMySQL && flavor.IsOceanBase():
		var args []any
		var conds []string
		if cfg.Database != "" {
			args = append(args, cfg.Database)
			conds = append(conds, "DATABASE_NAME = ?")
		}
		if cfg.Pattern != "" {
			args = append(args, cfg.Pattern)
			conds = append(conds, "OUTLINE_NAME LIKE ?")
		}
		where := ""
		if len(conds) > 0 {
			where = " WHERE " + joinAnd(conds)
		}
		if flavor == config.FlavorOceanBase3 {
			query := "SELECT OUTLINE_NAME, DATABASE_NAME, VISIBLE_SIGNATURE, SQL_TEXT," +
				" OUTLINE_TARGET, OUTLINE_SQL" +
				" FROM oceanbase.gv$outline" + where +
				" ORDER BY DATABASE_NAME, OUTLINE_NAME"
			return query, args, []string{
				"outline_name", "database_name", "visible_signature", "sql_text",
				"outline_target", "outline_sql",
			}, nil
		}
		query := "SELECT OUTLINE_NAME, DATABASE_NAME, VISIBLE_SIGNATURE, SQL_ID," +
			" OUTLINE_CONTENT, CREATE_TIME, MODIFY_TIME" +
			" FROM oceanbase.DBA_OB_OUTLINES" + where +
			" ORDER BY DATABASE_NAME, OUTLINE_NAME"
		return query, args, []string{
			"outline_name", "database_name", "visible_signature", "sql_id",
			"outline_content", "create_time", "modify_time",
		}, nil
	default:
		return "", nil, nil, errors.New("outline listing is supported only on OceanBase (-E mysql) and GaussDB(DWS) (-E gauss)")
	}
}

func joinAnd(parts []string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		out += " AND " + p
	}
	return out
}

// RunOutline executes the outline catalog query for a verified engine and writes
// its rows through the same renderer as every other `imex list` command.
func RunOutline(ctx context.Context, db *sql.DB, cfg *config.ListConfig, e backend.Engine, flavor config.Flavor, out io.Writer) (int, error) {
	query, args, columns, err := BuildOutlineQuery(e, cfg, flavor)
	if err != nil {
		return 0, err
	}
	return runRows(ctx, db, query, args, columns, cfg, out)
}

// RunWithQuery executes one prepared metadata query through the shared renderer.
func runRows(ctx context.Context, db *sql.DB, query string, args []any, columns []string, cfg *config.ListConfig, out io.Writer) (int, error) {
	// The metadata query is recorded like every other statement the tool sends, so
	// a run that returns the wrong columns can be read against the server log
	// without raising --log-level first. Its bound values go through SQLPreview and
	// stay redacted to type/length tags, the same rule every other echo follows.
	common.LogInteractionSQL(query, args...)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, errors.Wrap(err, "metadata query failed")
	}
	defer rows.Close()

	renderer := newRenderer(columns, !cfg.NoColNames, out)

	count := 0
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return count, errors.Wrap(err, "failed to read metadata row")
		}
		row := make([]*string, len(columns))
		for i := range values {
			if values[i].Valid {
				value := values[i].String
				row[i] = &value
			}
		}
		if err := renderer.WriteRow(row); err != nil {
			return count, errors.Wrap(err, "failed to write list output")
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return count, errors.Wrap(err, "metadata query failed")
	}
	if err := renderer.Close(); err != nil {
		return count, errors.Wrap(err, "failed to write list output")
	}
	return count, nil
}
