package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/list"
)

func validListCfg(object string) *config.ListConfig {
	cfg := config.NewListConfig()
	cfg.Object = object
	cfg.Password = "pass"
	// --type is bound only on tables (default base); mirror it here because
	// these tests build the config directly instead of parsing flags.
	switch object {
	case "tables":
		cfg.Type = "base"
	}
	return cfg
}

func TestValidateListConfigAcceptsEveryObject(t *testing.T) {
	for _, object := range []string{"databases", "tables", "views", "triggers", "procedures", "functions", "events"} {
		cfg := validListCfg(object)
		if err := validateListConfig(cfg); err != nil {
			t.Errorf("%s: %v", object, err)
		}
	}

	for _, object := range []string{"columns", "indexes"} {
		cfg := validListCfg(object)
		cfg.Database = "mydb"
		cfg.Table = "users"
		if err := validateListConfig(cfg); err != nil {
			t.Errorf("%s: %v", object, err)
		}
	}
}

func TestValidateListConfigRejectsMissingScope(t *testing.T) {
	for _, object := range []string{"columns", "indexes"} {
		cfg := validListCfg(object)
		err := validateListConfig(cfg)
		if err == nil || !strings.Contains(err.Error(), "--database is required for list "+object) {
			t.Errorf("%s without --database: %v", object, err)
		}
		if !common.IsUsageError(err) {
			t.Errorf("%s: error must be a usage error, got %T", object, err)
		}

		cfg.Database = "mydb"
		err = validateListConfig(cfg)
		if err == nil || !strings.Contains(err.Error(), "--table is required for list "+object) {
			t.Errorf("%s without --table: %v", object, err)
		}
		if !common.IsUsageError(err) {
			t.Errorf("%s: error must be a usage error, got %T", object, err)
		}
	}
}

func TestValidateListConfigRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		edit func(*config.ListConfig)
		want string
	}{
		{"password", func(c *config.ListConfig) { c.Password = "" }, "--password is required (or set IMEX_PASSWORD)"},
		{"user", func(c *config.ListConfig) { c.User = "" }, "--user is required"},
		{"host", func(c *config.ListConfig) { c.Host = "" }, "--host is required"},
		{"port", func(c *config.ListConfig) { c.Port = 0 }, "invalid --port"},
		{"log level", func(c *config.ListConfig) { c.LogLevel = "verbose" }, "invalid --log-level"},
		{"charset", func(c *config.ListConfig) { c.DefaultCharset = "klingon" }, "invalid --default-charset"},
		{"table type", func(c *config.ListConfig) { c.Type = "nonsense" }, "invalid --type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validListCfg("tables")
			tc.edit(cfg)
			err := validateListConfig(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want substring %q", err, tc.want)
			}
			if !common.IsUsageError(err) {
				t.Fatalf("error must be a usage error, got %T", err)
			}
		})
	}
}

func TestValidateListConfigProceduresAndFunctions(t *testing.T) {
	// procedures and functions are separate subcommands: no --type flag, so a
	// hand-built config with the zero Type must validate for both.
	for _, object := range []string{"procedures", "functions"} {
		cfg := validListCfg(object)
		if cfg.Type != "" {
			t.Errorf("%s: expected no preset --type, got %q", object, cfg.Type)
		}
		if err := validateListConfig(cfg); err != nil {
			t.Errorf("%s: %v", object, err)
		}
	}
	// The retired routines class is no longer a CLI object.
	if err := validateListConfig(validListCfg("routines")); err == nil {
		t.Error("retired routines object must not validate")
	}
}

func TestListCommandTree(t *testing.T) {
	cmd := newListCmd()
	// Aligned with `show` and `compare`: the full name is the canonical Use and
	// the short name is a registered alias, so both spellings resolve to one
	// leaf. An empty alias (views) means only the full name resolves.
	want := map[string]string{
		"databases": "dbs", "schemas": "sche", "tables": "tab", "views": "",
		"columns": "col", "indexes": "idx", "triggers": "trg",
		"procedures": "proc", "functions": "func", "events": "evt", "outlines": "otl",
	}
	if len(cmd.Commands()) != len(want) {
		t.Fatalf("subcommands = %d, want %d", len(cmd.Commands()), len(want))
	}
	for full, alias := range want {
		byFull, _, e2 := cmd.Find([]string{full})
		if e2 != nil {
			t.Errorf("%q: find error %v", full, e2)
			continue
		}
		if byFull.Name() != full {
			t.Errorf("%q canonical Name = %q, want %q", full, byFull.Name(), full)
		}
		if alias != "" {
			byAlias, _, e1 := cmd.Find([]string{alias})
			if e1 != nil {
				t.Errorf("%q / %q: find error %v", alias, full, e1)
				continue
			}
			if byAlias != byFull {
				t.Errorf("%q and %q resolved to different commands", alias, full)
			}
		}
	}
}

func TestListCommandAliases(t *testing.T) {
	// The full name is canonical and the short name is the alias, so each leaf
	// with a short name carries it in Aliases. Views has none and must register
	// no alias at all.
	want := map[string]string{
		"databases": "dbs", "schemas": "sche", "tables": "tab", "views": "",
		"columns": "col", "indexes": "idx", "triggers": "trg",
		"procedures": "proc", "functions": "func", "events": "evt", "outlines": "otl",
	}
	cmd := newListCmd()
	for full, alias := range want {
		found, _, err := cmd.Find([]string{full})
		if err != nil {
			t.Errorf("full %q: %v", full, err)
			continue
		}
		if found.Name() != full {
			t.Errorf("full %q resolved to leaf %q, want canonical %q", full, found.Name(), full)
		}
		if alias == "" {
			if len(found.Aliases) != 0 {
				t.Errorf("leaf %q aliases = %v, want none (no short name)", full, found.Aliases)
			}
			continue
		}
		if !containsName(found.Aliases, alias) {
			t.Errorf("leaf %q aliases = %v, want to include %q", full, found.Aliases, alias)
		}
	}
}

// TestListRetiredAliases pins that the old short spellings (sch/vws/prc/fcn)
// no longer resolve on the list command tree.
func TestListRetiredAliases(t *testing.T) {
	cmd := newListCmd()
	// A matched short name resolves to a real object leaf; an unmatched one
	// falls through to the parent command ("list"). Accepting any object leaf
	// here would mean the retired alias still works.
	objects := map[string]bool{}
	for _, o := range list.Objects() {
		objects[o] = true
	}
	for _, old := range []string{"sch", "vws", "prc", "fcn", "rtn"} {
		leaf, _, err := cmd.Find([]string{old})
		if err != nil {
			continue
		}
		if objects[leaf.Name()] {
			t.Errorf("list %s still resolves to object %s (retired alias)", old, leaf.Name())
		}
	}
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestListHasNoFormatFlag(t *testing.T) {
	cmd := newListCmd()
	found, _, err := cmd.Find([]string{"databases"})
	if err != nil {
		t.Fatal(err)
	}
	if flag := found.Flags().Lookup("format"); flag != nil {
		t.Fatalf("--format must be gone, found %q", flag.Usage)
	}
	if err := found.ParseFlags([]string{"-f", "table"}); err == nil {
		t.Fatal("-f must be an unknown flag")
	}
}

func TestListHelpLinesStayWithinTheLimit(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"databases", "--help"},
		{"tables", "--help"},
		{"views", "--help"},
		{"columns", "--help"},
		{"indexes", "--help"},
		{"triggers", "--help"},
		{"procedures", "--help"},
		{"functions", "--help"},
		{"events", "--help"},
	} {
		cmd := newListCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		for _, line := range strings.Split(out.String(), "\n") {
			if len(line) > 118 {
				t.Errorf("%v: line is %d bytes: %q", args, len(line), line)
			}
		}
	}
}

func TestListWithoutObjectIsUsageError(t *testing.T) {
	cmd := newListCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(nil)
	err := cmd.Execute()
	if err == nil || !common.IsUsageError(err) {
		t.Fatalf("got %v, want a usage error", err)
	}
	if !strings.Contains(err.Error(), "needs an object subcommand: "+strings.Join(list.FullNames(), ", ")) {
		t.Errorf("error = %v", err)
	}
}

func TestListUnknownObjectIsUsageError(t *testing.T) {
	cmd := newListCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"tabel"})
	err := cmd.Execute()
	if err == nil || !common.IsUsageError(err) {
		t.Fatalf("got %v, want a usage error", err)
	}
	if !strings.Contains(err.Error(), `unknown object subcommand "tabel"`) {
		t.Errorf("error = %v", err)
	}
}

// TestConnConfigForKeepsNamespaceNamesOutOfTheDMDsn covers the two DM commands
// whose --database filters a catalogue row instead of selecting a schema. The
// server reads the DSN's schema parameter at login, so a value that is fine to
// filter by ("DAMENG" for the one database, a missing schema for `list schemas`
// which should answer 0 rows) would otherwise fail the connection with -2103.
// Every other object, and every other engine, keeps the value.
// TestNamespaceListIgnoresEnvDatabase pins the fix for `list sch` returning a
// single row when IMEX_DATABASE is exported in the shell. The two namespace
// enumerators drop an env-supplied database from the metadata query while
// keeping it on the connection config (engines that need a DSN database still
// dial); an explicit --database and every other object are untouched.
func TestNamespaceListIgnoresEnvDatabase(t *testing.T) {
	for _, object := range []string{list.ObjectDatabases, list.ObjectSchemas} {
		cfg := validListCfg(object)
		cfg.Database = "oceanbase"

		// env supplied -> cleared in the query copy, reported for the log
		qcfg, dropped := queryConfigForNamespaceList(object, cfg, connEnvReport{used: []string{"IMEX_DATABASE"}})
		if qcfg.Database != "" {
			t.Errorf("%s: query copy kept database %q", object, qcfg.Database)
		}
		if dropped != "oceanbase" {
			t.Errorf("%s: dropped = %q, want oceanbase", object, dropped)
		}
		if cfg.Database != "oceanbase" {
			t.Errorf("%s: connection config was mutated: %q", object, cfg.Database)
		}

		// explicit --database (env not used) -> untouched
		qcfg, dropped = queryConfigForNamespaceList(object, cfg, connEnvReport{})
		if qcfg.Database != "oceanbase" || dropped != "" {
			t.Errorf("%s: explicit database changed: db=%q dropped=%q", object, qcfg.Database, dropped)
		}
	}
}

func TestNonNamespaceListKeepsEnvDatabase(t *testing.T) {
	for _, object := range []string{list.ObjectTables, list.ObjectViews, list.ObjectColumns, list.ObjectIndexes} {
		cfg := validListCfg(object)
		cfg.Database = "mydb"
		qcfg, dropped := queryConfigForNamespaceList(object, cfg, connEnvReport{used: []string{"IMEX_DATABASE"}})
		if qcfg.Database != "mydb" || dropped != "" {
			t.Errorf("%s: env database must stay: db=%q dropped=%q", object, qcfg.Database, dropped)
		}
	}
}

func TestConnEnvSupplied(t *testing.T) {
	rep := connEnvReport{used: []string{"IMEX_ENGINE", "IMEX_DATABASE"}}
	if !rep.supplied("IMEX_DATABASE") || !rep.supplied("IMEX_ENGINE") {
		t.Error("supplied must report variables that were applied")
	}
	if rep.supplied("IMEX_HOST") || rep.supplied("") {
		t.Error("supplied must reject variables that were not applied")
	}
}

func TestConnConfigForKeepsNamespaceNamesOutOfTheDMDsn(t *testing.T) {
	cfg := validListCfg(list.ObjectDatabases)
	cfg.Database = "DAMENG"

	for _, object := range []string{list.ObjectDatabases, list.ObjectSchemas} {
		if got := connConfigFor(backend.EngineDM, object, cfg); got.Database != "" {
			t.Errorf("dm %s must not send --database to the DSN, got %q", object, got.Database)
		}
	}
	if cfg.Database != "DAMENG" {
		t.Fatalf("the filter value was consumed: %q", cfg.Database)
	}
	for _, object := range []string{list.ObjectTables, list.ObjectColumns, list.ObjectIndexes} {
		if got := connConfigFor(backend.EngineDM, object, cfg); got.Database != "DAMENG" {
			t.Errorf("dm %s must keep --database in the DSN, got %q", object, got.Database)
		}
	}
	for _, e := range []backend.Engine{backend.EngineMySQL, backend.EnginePG} {
		for _, object := range []string{list.ObjectDatabases, list.ObjectSchemas} {
			if got := connConfigFor(e, object, cfg); got.Database != "DAMENG" {
				t.Errorf("%s %s must keep --database in the DSN, got %q", e, object, got.Database)
			}
		}
	}
}
