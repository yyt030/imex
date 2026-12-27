package backend

import (
	"context"
	"database/sql"

	"github.com/pkg/errors"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// VersionProbeSQL is the single statement used to identify a MySQL-protocol
// server. cmd scripts and sqlfuzz both send this exact text, so the server-side
// statement contract stays byte-identical across both paths.
const VersionProbeSQL = "SELECT VERSION()"

// DetectFlavor asks a MySQL-protocol server for VERSION() once and returns the
// classified flavor plus the raw version string (used in usage errors). A probe
// error or an empty result is reported as an error: callers must never fall
// through to OceanBase-only system catalog queries on an unverified server.
func DetectFlavor(ctx context.Context, db *sql.DB) (config.Flavor, string, error) {
	common.LogInteractionSQL(VersionProbeSQL)
	var version sql.NullString
	if err := db.QueryRowContext(ctx, common.TagSQL(VersionProbeSQL)).Scan(&version); err != nil {
		return config.FlavorMySQL, "", errors.Wrap(err, "version probe failed")
	}
	return config.ParseFlavor(version.String), version.String, nil
}
