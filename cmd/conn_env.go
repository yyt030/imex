package cmd

import (
	"os"
	"strconv"
	"strings"

	"github.com/spf13/pflag"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// connEnvSources pairs each connection flag with the environment variable that
// can supply its value. The order is the order the resolved variables are
// reported in the log record, and matches registerConnFlags: engine first (it
// decides the backend), then the five address/credential fields. IMEX_ENGINE is
// a source like any other here, so the flag > env > default rule below applies
// to it too. With the flag absent, IMEX_ENGINE is what satisfies the CLI's
// required-engine check (cmd/engine.go); an empty default left over from both
// being unset is rejected there, not filled in here.
var connEnvSources = []struct {
	flag string
	env  string
}{
	{"engine", "IMEX_ENGINE"},
	{"host", "IMEX_HOST"},
	{"port", "IMEX_PORT"},
	{"user", "IMEX_USER"},
	{"password", "IMEX_PASSWORD"},
	{"database", "IMEX_DATABASE"},
}

// toConnEnvSources is the right-hand mirror of connEnvSources for `compare`.
// The right table is named by --to-* flags on purpose (the short connection
// flags belong to the left side), so its environment uses the matching
// IMEX_TO_* names. The seven entries cover the same six connection fields as
// the left side plus the right table name: unlike the left table (--table has
// no env), a compare run can be described entirely by --to-* flags or by the
// environment, which is what makes it usable from a container with two sets of
// injected credentials. A right-side variable never falls back to its left
// counterpart — cross-engine compares must dial two independent endpoints.
var toConnEnvSources = []struct {
	flag string
	env  string
}{
	{"to-engine", "IMEX_TO_ENGINE"},
	{"to-host", "IMEX_TO_HOST"},
	{"to-port", "IMEX_TO_PORT"},
	{"to-user", "IMEX_TO_USER"},
	{"to-password", "IMEX_TO_PASSWORD"},
	{"to-database", "IMEX_TO_DATABASE"},
	{"to-table", "IMEX_TO_TABLE"},
}

// connEnvReport says which environment variables took effect. It is returned
// rather than logged in place because the logger is only initialised after
// parameter validation, so a value that fails validation must be reportable
// without needing a live logger.
type connEnvReport struct {
	used []string
}

// supplied reports whether the named environment variable actually took
// effect — i.e. it was non-blank and its flag was not set explicitly. Callers
// use it to tell an environment-injected value from a typed flag without
// repeating applyConnEnv's precedence rule (flag > env > default).
func (r connEnvReport) supplied(env string) bool {
	for _, e := range r.used {
		if e == env {
			return true
		}
	}
	return false
}

// applyConnEnv fills the connection fields from the environment.
//
// Precedence is explicit flag > environment > flag default. "Explicit" is
// decided by FlagSet.Changed, never by comparing the value against the default:
// a user who types `-u root` while IMEX_USER=gd is in the shell has stated an
// intention that the environment must not overwrite, even though root is also
// the built-in default. Inferring "equals the default, so it was not asked for"
// would let a stale environment silently redirect a run to another account —
// the worst possible failure for a tool that writes to the database.
//
// This is the opposite of the four IMEX_* behaviour switches (IMEX_LOG_FORMAT,
// IMEX_ERROR_STACK, IMEX_ECHO_SQL_VALUES, IMEX_NO_SQL_TAG), where the
// environment overrides the flag. The split is deliberate: a switch changes how
// a run is reported, while connection values decide which server is touched.
//
// A variable set to an empty or whitespace-only value counts as unset, matching
// how IMEX_LOG_FORMAT is read. IMEX_PORT is range-checked here so a bad value
// names the variable that carried it instead of surfacing as "invalid --port".
func applyConnEnv(f *pflag.FlagSet, c *config.Config) (connEnvReport, error) {
	var rep connEnvReport

	for _, src := range connEnvSources {
		value := strings.TrimSpace(os.Getenv(src.env))
		if value == "" || f.Changed(src.flag) {
			continue
		}

		switch src.flag {
		case "engine":
			c.Engine = value
		case "host":
			c.Host = value
		case "port":
			// A comma-separated IMEX_PORT is the multi-address form; it is kept
			// raw for resolveConnectionAddrs, which pairs it with IMEX_HOST and
			// reports the same usage errors as --port. A single plain number
			// keeps the original range check (and its exact error message) here
			// so a one-address run is unchanged.
			if strings.Contains(value, ",") {
				c.PortSpec = value
			} else {
				n, err := strconv.Atoi(value)
				if err != nil || n < 1 || n > 65535 {
					return rep, common.Usagef("invalid IMEX_PORT %q: must be a port number between 1 and 65535", value)
				}
				c.Port = n
				c.PortSpec = ""
			}
		case "user":
			c.User = value
		case "password":
			c.Password = value
		case "database":
			c.Database = value
		}
		rep.used = append(rep.used, src.env)
	}
	return rep, nil
}

// applyToConnEnv fills the right side of a compare run from the IMEX_TO_*
// variables. It is the exact mirror of applyConnEnv: explicit flag > env >
// flag default, Changed() decides "explicit", blank means unset, and IMEX_TO_PORT
// is range-checked where it is read so a bad value names the variable that
// carried it. The right table name (--to-table / IMEX_TO_TABLE) lives on the
// CompareConfig rather than on the inner Config, hence the second argument.
func applyToConnEnv(f *pflag.FlagSet, cfg *config.CompareConfig) (connEnvReport, error) {
	var rep connEnvReport

	for _, src := range toConnEnvSources {
		value := strings.TrimSpace(os.Getenv(src.env))
		if value == "" || f.Changed(src.flag) {
			continue
		}

		switch src.flag {
		case "to-engine":
			cfg.Right.Engine = value
		case "to-host":
			cfg.Right.Host = value
		case "to-port":
			// Same two shapes as IMEX_PORT: a comma list is kept raw for
			// resolveConnectionAddrs; a single number takes the range check
			// here so a one-address run is unchanged.
			if strings.Contains(value, ",") {
				cfg.Right.PortSpec = value
			} else {
				n, err := strconv.Atoi(value)
				if err != nil || n < 1 || n > 65535 {
					return rep, common.Usagef("invalid IMEX_TO_PORT %q: must be a port number between 1 and 65535", value)
				}
				cfg.Right.Port = n
				cfg.Right.PortSpec = ""
			}
		case "to-user":
			cfg.Right.User = value
		case "to-password":
			cfg.Right.Password = value
		case "to-database":
			cfg.Right.Database = value
		case "to-table":
			cfg.RightTable = value
		}
		rep.used = append(rep.used, src.env)
	}
	return rep, nil
}

// logConnEnv reports the outcome of applyConnEnv once the logger exists. Only
// variable names are ever printed: an environment value can be a password, and
// IMEX_PASSWORD may hold an ENC: ciphertext whose plaintext must stay private.
// The messages keep the repo's lowercase "<object> <event>" vocabulary, so the
// variable name is an attribute rather than the first word of the message.
func logConnEnv(rep connEnvReport) {
	if len(rep.used) > 0 {
		common.Logger.Info("connection values supplied by environment", "variables", rep.used)
	}
}
