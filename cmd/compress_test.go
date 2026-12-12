package cmd

import (
	"strings"
	"testing"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

func TestResolveCompress(t *testing.T) {
	t.Setenv("IMEX_COMPRESS", "")
	cases := []struct {
		name     string
		flag     string
		env      string
		fallback string
		want     string
	}{
		{"flag beats env and fallback", "zstd", "none", "none", "zstd"},
		{"env beats fallback", "", "zstd", "none", "zstd"},
		{"fallback when neither given", "", "", "none", "none"},
		{"auto fallback for import", "", "", "", ""},
		{"explicit none beats env zstd", "none", "zstd", "none", "none"},
		{"flag trimmed", "  zstd  ", "", "none", "zstd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("IMEX_COMPRESS", tc.env)
			if got := resolveCompress(tc.flag, tc.fallback); got != tc.want {
				t.Errorf("resolveCompress(%q,%q,%q) = %q, want %q", tc.flag, tc.env, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestValidateCompressionValue(t *testing.T) {
	for _, v := range []string{"", "none", "zstd"} {
		if err := validateCompression(v); err != nil {
			t.Errorf("validateCompression(%q) unexpected error: %v", v, err)
		}
	}
	for _, v := range []string{"gzip", "snappy", "ZSTD", "bogus"} {
		if err := validateCompression(v); err == nil || !common.IsUsageError(err) {
			t.Errorf("validateCompression(%q) = %v, want usage error", v, err)
		}
	}
}

func TestCompressionCLIContract(t *testing.T) {
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb"}
	exportArgs := append(append([]string{}, base...), "-o", "/tmp/out.del", "-q", "SELECT 1")
	importArgs := append(append([]string{}, base...), "-i", "/tmp/in.del", "-t", "users")

	cases := []struct {
		name     string
		sub      string
		format   string
		flags    []string
		reject   bool
		contains string
	}{
		{"export zstd on del", "export", "del", []string{"--compress", "zstd"}, false, ""},
		{"export zstd on sql", "export", "sql", []string{"--compress", "zstd"}, false, ""},
		{"export none on del", "export", "del", []string{"--compress", "none"}, false, ""},
		{"export bad value", "export", "del", []string{"--compress", "gzip"}, true, "--compress"},
		{"export zstd with parquet", "export", "parquet", []string{"--compress", "zstd", "--parquet-compression", "zstd"}, true, "--compress"},
		{"import zstd on del", "import", "del", []string{"--compress", "zstd"}, false, ""},
		{"import bad value", "import", "del", []string{"--compress", "bogus"}, true, "--compress"},
		{"import zstd with parquet", "import", "parquet", []string{"--compress", "zstd"}, true, "--compress"},
		// Auto (no --compress) with parquet must stay legal: the suffix hint is
		// resolved at read time, not by the flag-scope validator.
		{"import parquet without compress", "import", "parquet", nil, false, ""},
	}
	for _, tc := range cases {
		args := exportArgs
		if tc.sub == "import" {
			args = importArgs
		}
		args = append(append(append([]string{}, args...), "-f", tc.format), tc.flags...)
		err := validateOnly(t, tc.sub, args)
		if tc.reject {
			if err == nil {
				t.Errorf("%s: expected usage error, got nil", tc.name)
				continue
			}
			if !common.IsUsageError(err) || !strings.Contains(err.Error(), tc.contains) {
				t.Errorf("%s: err = %v, want usage error containing %q", tc.name, err, tc.contains)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
	}
}

func TestCompressionEnvViaValidate(t *testing.T) {
	// IMEX_COMPRESS must reach validation exactly like a typed flag: a bad env
	// value is a usage error, and a good one on parquet is refused by scope.
	base := []string{"-h", "127.0.0.1", "-u", "root", "-p", "pass", "-D", "mydb", "-o", "/tmp/out.del", "-q", "SELECT 1", "-f", "del"}
	t.Setenv("IMEX_COMPRESS", "zstd")
	if err := validateOnly(t, "export", base); err != nil {
		t.Errorf("valid env IMEX_COMPRESS rejected: %v", err)
	}
	t.Setenv("IMEX_COMPRESS", "bogus")
	err := validateOnly(t, "export", base)
	if err == nil || !common.IsUsageError(err) || !strings.Contains(err.Error(), "--compress") {
		t.Errorf("bad IMEX_COMPRESS = %v, want usage error naming --compress", err)
	}
}

func TestCompressionsEnum(t *testing.T) {
	got := strings.Join(config.Compressions(), ",")
	if got != "none,zstd" {
		t.Errorf("Compressions() = %q, want \"none,zstd\"", got)
	}
}
