package backend

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/common"
)

var oceanBaseVersionSuffix = regexp.MustCompile(`(?i)v([0-9]+)\.`)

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

// OceanBaseMajor extracts the major version from an OceanBase VERSION() string
// such as "5.7.25-OceanBase_CE-v3.2.3" (3) or "5.7.25-OceanBase_CE-v4.4.2.1"
// (4). It returns 0 when no version suffix can be parsed, in which case callers
// fall back to the 4.x catalogue (DBA_OB_OUTLINES).
func OceanBaseMajor(version string) int {
	m := oceanBaseVersionSuffix.FindStringSubmatch(version)
	if len(m) != 2 {
		return 0
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return major
}
