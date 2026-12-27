package config

import (
	"regexp"
	"strconv"
	"strings"
)

// Flavor classifies a server on the MySQL wire protocol beyond the engine
// itself. OceanBase speaks MySQL's protocol and shares -E mysql with MySQL and
// MariaDB, so its identity — and its major version — is only known after
// SELECT VERSION().
type Flavor int

const (
	// FlavorMySQL is plain MySQL / MariaDB (or an unprobed MySQL-protocol server).
	FlavorMySQL Flavor = iota
	// FlavorOceanBase3 is OceanBase 3.x, whose outline catalog is oceanbase.gv$outline.
	FlavorOceanBase3
	// FlavorOceanBase4 is OceanBase 4.x, whose outline catalog is oceanbase.DBA_OB_OUTLINES.
	FlavorOceanBase4
)

var oceanBaseVersionSuffix = regexp.MustCompile(`(?i)v([0-9]+)\.`)

// ParseFlavor maps a VERSION() string to a Flavor. Any version string without
// "oceanbase" is FlavorMySQL; an OceanBase string whose major version cannot be
// parsed falls back to FlavorOceanBase4 (the current catalogue).
func ParseFlavor(version string) Flavor {
	if !strings.Contains(strings.ToLower(version), "oceanbase") {
		return FlavorMySQL
	}
	if m := oceanBaseVersionSuffix.FindStringSubmatch(version); len(m) == 2 {
		if major, err := strconv.Atoi(m[1]); err == nil && major == 3 {
			return FlavorOceanBase3
		}
	}
	return FlavorOceanBase4
}

// IsOceanBase reports whether the server identified itself as OceanBase.
func (f Flavor) IsOceanBase() bool {
	return f == FlavorOceanBase3 || f == FlavorOceanBase4
}

// Major returns 3 or 4 for OceanBase, and 0 for plain MySQL / an unprobed server.
func (f Flavor) Major() int {
	switch f {
	case FlavorOceanBase3:
		return 3
	case FlavorOceanBase4:
		return 4
	default:
		return 0
	}
}
