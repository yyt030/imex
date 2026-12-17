package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/imex/internal/config"
)

func validSqlfuzzConfig() *config.SqlfuzzConfig {
	cfg := config.NewSqlfuzzConfig()
	cfg.Left.Engine = "mysql"
	cfg.Left.Host = "127.0.0.1"
	cfg.Left.User = "root"
	cfg.Left.Password = "pw"
	cfg.Left.Database = "db1"
	cfg.Right.Engine = "mysql"
	cfg.Right.Host = "127.0.0.1"
	cfg.Right.User = "root"
	cfg.Right.Password = "pw"
	cfg.Right.Database = "db2"
	cfg.XML = "/tmp/mapper.xml"
	cfg.SampleTables = []string{"users"}
	cfg.Iterations = 10
	cfg.SampleRows = 50
	return cfg
}

func TestValidateSqlfuzzConfig(t *testing.T) {
	le, _ := parseEngine("mysql")
	re, _ := parseEngine("mysql")
	tests := []struct {
		name    string
		mutate  func(*config.SqlfuzzConfig)
		wantErr string
	}{
		{"valid", func(*config.SqlfuzzConfig) {}, ""},
		{"no xml", func(c *config.SqlfuzzConfig) { c.XML = "" }, "--xml"},
		{"no sample table", func(c *config.SqlfuzzConfig) { c.SampleTables = nil }, "--sample-table"},
		{"iterations zero", func(c *config.SqlfuzzConfig) { c.Iterations = 0 }, "--iterations"},
		{"sample rows zero", func(c *config.SqlfuzzConfig) { c.SampleRows = 0 }, "--sample-rows"},
		{"no right database", func(c *config.SqlfuzzConfig) { c.Right.Database = "" }, "--to-database"},
		{"no left password", func(c *config.SqlfuzzConfig) { c.Left.Password = "" }, "--password"},
		{"no right password", func(c *config.SqlfuzzConfig) { c.Right.Password = "" }, "--to-password"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validSqlfuzzConfig()
			tt.mutate(cfg)
			err := validateSqlfuzzConfig(cfg, le, re)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestApplyToConnEnvConfig(t *testing.T) {
	t.Setenv("IMEX_TO_ENGINE", "pg")
	t.Setenv("IMEX_TO_HOST", "db.example.com")
	t.Setenv("IMEX_TO_PORT", "5432")
	t.Setenv("IMEX_TO_USER", "envuser")
	t.Setenv("IMEX_TO_PASSWORD", "envpw")
	t.Setenv("IMEX_TO_DATABASE", "envdb")

	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	// Register the flags so Changed() can be consulted.
	fs.String("to-engine", "", "")
	fs.String("to-host", "", "")
	fs.Int("to-port", 0, "")
	fs.String("to-user", "", "")
	fs.String("to-password", "", "")
	fs.String("to-database", "", "")
	fs.Parse([]string{"--to-host", "explicit-host"}) // explicit beats env

	cfg := config.NewExecConfig().Config // a defaultConfig() copy
	rep, err := applyToConnEnvConfig(fs, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	// --to-host was set explicitly, so IMEX_TO_HOST must NOT overwrite it.
	// applyToConnEnvConfig leaves the field as the constructor seeded it; in
	// the real command pflag has already bound "explicit-host" into cfg.Host.
	if cfg.Engine != "pg" || cfg.Host != "127.0.0.1" || cfg.Port != 5432 ||
		cfg.User != "envuser" || cfg.Password != "envpw" || cfg.Database != "envdb" {
		t.Fatalf("unexpected config: engine=%q host=%q port=%d user=%q pw=%q db=%q",
			cfg.Engine, cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Database)
	}
	if len(rep.used) == 0 {
		t.Fatal("env usage report empty")
	}
}

func TestSqlfuzzCommandRegistered(t *testing.T) {
	found := false
	for _, c := range rootCmd.Commands() {
		if c.Name() == "sqlfuzz" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("sqlfuzz command not registered on root")
	}
}

func TestSqlfuzzHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzCmd()
	f := cmd.Flags()
	for _, name := range []string{"xml", "sample-table", "iterations", "seed", "to-engine", "to-database"} {
		if f.Lookup(name) == nil {
			t.Errorf("missing flag --%s", name)
		}
	}
}

func TestSqlfuzzSubcommandsRegistered(t *testing.T) {
	root := newSqlfuzzCmd()
	want := map[string]bool{"gen": false, "run": false, "cmp": false}
	for _, c := range root.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("sqlfuzz subcommand %q not registered", name)
		}
	}
}

func TestSqlfuzzGenHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzGenCmd()
	for _, name := range []string{"xml", "out-dir", "sample-table", "sample-file", "dump-sample", "iterations-per-id", "seed", "select-id", "dedup", "engine", "host", "database"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("gen missing flag --%s", name)
		}
	}
}

func TestSqlfuzzRunHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzRunCmd()
	for _, name := range []string{"sql-dir", "report", "repeat", "warmup", "digest-only", "fail-fast", "engine", "host", "database"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("run missing flag --%s", name)
		}
	}
}

func TestSqlfuzzCmpHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzCmpCmd()
	for _, name := range []string{"left-report", "right-report", "output", "show-same", "fail-on-diff", "latency-ratio", "no-overwrite"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("cmp missing flag --%s", name)
		}
	}
}

func TestValidateSqlfuzzGenConfig(t *testing.T) {
	base := func() *config.SqlfuzzGenConfig {
		c := config.NewSqlfuzzGenConfig()
		c.Left.Engine = "mysql"
		c.Left.Host = "127.0.0.1"
		c.Left.User = "root"
		c.Left.Password = "pw"
		c.Left.Database = "db1"
		c.XML = "/tmp/m.xml"
		c.OutDir = "/tmp/out"
		c.SampleTables = []string{"users"}
		return c
	}
	tests := []struct {
		name    string
		mutate  func(*config.SqlfuzzGenConfig)
		wantErr string
	}{
		{"valid", func(*config.SqlfuzzGenConfig) {}, ""},
		{"no xml", func(c *config.SqlfuzzGenConfig) { c.XML = "" }, "--xml"},
		{"no out-dir", func(c *config.SqlfuzzGenConfig) { c.OutDir = "" }, "--out-dir"},
		{"no sample source", func(c *config.SqlfuzzGenConfig) { c.SampleTables = nil }, "--sample-table"},
		{"offline ok without db", func(c *config.SqlfuzzGenConfig) {
			c.SampleFile = "/tmp/s.json"
			c.SampleTables = nil
			c.Left.Password = ""
		}, ""},
		{"iterations zero", func(c *config.SqlfuzzGenConfig) { c.IterationsPerID = 0 }, "--iterations-per-id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateSqlfuzzGenConfig(cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateSqlfuzzCmpConfig(t *testing.T) {
	base := func() *config.SqlfuzzCmpConfig {
		c := config.NewSqlfuzzCmpConfig()
		c.LeftReport = "/tmp/l.jsonl"
		c.RightReport = "/tmp/r.jsonl"
		return c
	}
	if err := validateSqlfuzzCmpConfig(base()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	c := base()
	c.LeftReport = ""
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--left-report") {
		t.Fatalf("want --left-report error, got %v", err)
	}
	c = base()
	c.LatencyRatio = -1
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--latency-ratio") {
		t.Fatalf("want --latency-ratio error, got %v", err)
	}
}
