package cmd

import (
	"testing"

	"github.com/imex/internal/config"
)

func TestCompareVariablesRegistered(t *testing.T) {
	cases := []struct {
		path []string
		want string
	}{
		{[]string{"compare", "variables"}, "variables"},
		{[]string{"compare", "vars"}, "variables"},
		{[]string{"cmp", "variables"}, "variables"},
		{[]string{"cmp", "vars"}, "variables"},
	}
	for _, c := range cases {
		leaf, _, err := rootCmd.Find(c.path)
		if err != nil {
			t.Errorf("Find(%v): %v", c.path, err)
			continue
		}
		if leaf.Name() != c.want {
			t.Errorf("Find(%v) = %q, want %q", c.path, leaf.Name(), c.want)
		}
	}
}

func TestCompareVariablesFlagSurface(t *testing.T) {
	cmd := newCompareVariablesCmd()
	// Must have the two connection sides and report flags.
	for _, name := range []string{
		"engine", "host", "port", "user", "password", "database",
		"to-engine", "to-host", "to-port", "to-user", "to-password", "to-database",
		"fail-on-diff", "show-same", "output", "no-overwrite", "messages",
	} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("compare variables missing flag --%s", name)
		}
	}
	// Must NOT have the table/structure flags: server variables need no object.
	for _, name := range []string{"table", "to-table", "header", "ignore-columns", "ignore-attrs"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("compare variables should not have flag --%s", name)
		}
	}
}

func TestValidateCompareVariablesConfig(t *testing.T) {
	base := func() *config.CompareConfig {
		cfg := config.NewCompareConfig()
		cfg.Left.Engine = "mysql"
		cfg.Left.Host = "127.0.0.1"
		cfg.Left.User = "root"
		cfg.Left.Password = "pw"
		cfg.Right.Engine = "mysql"
		cfg.Right.Host = "127.0.0.1"
		cfg.Right.User = "root"
		cfg.Right.Password = "pw"
		return cfg
	}

	if err := validateCompareVariablesConfig(base()); err != nil {
		t.Errorf("valid config rejected: %v", err)
	}

	// No table or database required — that is the whole point of this command.
	cfg := base()
	cfg.LeftTable, cfg.RightTable = "", ""
	cfg.Left.Database, cfg.Right.Database = "", ""
	if err := validateCompareVariablesConfig(cfg); err != nil {
		t.Errorf("config without table/database rejected: %v", err)
	}

	// Missing password on either side is a usage error.
	for _, mutate := range []func(*config.CompareConfig){
		func(c *config.CompareConfig) { c.Left.Password = "" },
		func(c *config.CompareConfig) { c.Right.Password = "" },
		func(c *config.CompareConfig) { c.Left.Engine = "" },
		func(c *config.CompareConfig) { c.Right.Engine = "" },
	} {
		c := base()
		mutate(c)
		if err := validateCompareVariablesConfig(c); err == nil {
			t.Error("invalid config accepted by validateCompareVariablesConfig")
		}
	}
}
