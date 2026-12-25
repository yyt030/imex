package backend

import (
	"context"
	"database/sql"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/common"
)

// DetectOceanBase asks a MySQL-protocol server for VERSION() and reports the
// version string plus whether it is OceanBase. OceanBase speaks the MySQL wire
// protocol and identifies itself as e.g. "5.7.25-OceanBase_CE-v4.4.2.1", so the
// version string is the only reliable signal before emitting OceanBase-only
// system catalog queries (such as oceanbase.DBA_OB_OUTLINES).
//
// A probe error, an empty result, or a scanning failure is reported as "not
// OceanBase" with the error attached: callers must never fall through to
// OceanBase-only SQL on an unverified server.
func DetectOceanBase(ctx context.Context, db *sql.DB) (string, bool, error) {
	const probe = "SELECT VERSION()"
	common.LogInteractionSQL(probe)
	var version sql.NullString
	if err := db.QueryRowContext(ctx, common.TagSQL(probe)).Scan(&version); err != nil {
		return "", false, errors.Wrap(err, "version probe failed")
	}
	return version.String, strings.Contains(strings.ToLower(version.String), "oceanbase"), nil
}
