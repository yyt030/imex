package list

import (
	"context"
	"database/sql"
	"io"

	"github.com/imex/internal/config"
)

// Run executes one list query and writes its rows to out. It returns the number
// of data rows written (not counting the header).
//
// The query runs before the renderer is created, so a usage or SQL error never
// produces a header for rows that do not exist. The table renderer buffers all
// rows and writes once, so a failed run leaves no partial table behind.
func Run(ctx context.Context, db *sql.DB, cfg *config.ListConfig, out io.Writer) (int, error) {
	query, args, columns, err := BuildQuery(cfg)
	if err != nil {
		return 0, err
	}
	return runRows(ctx, db, query, args, columns, cfg, out)
}
