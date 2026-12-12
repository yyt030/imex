package cmd

import (
	"strings"
	"testing"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

func TestResolveCompress(t *testing.T) {
	cases := []struct {
		name     string
		flag     string
		fallback string
		want     string
	}{
		{"explicit flag beats fallback", "zstd", "none", "zstd"},
		{"fallback when flag absent", "", "none", "none"},
		{"auto fallback for import", "", "", ""},
		{"explicit none kept", "none", "none", "none"},
		{"flag trimmed", "  zstd  ", "none", "zstd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveCompress(tc.flag, tc.fallback); got != tc.want {
				t.Errorf("resolveCompress(%q,%q) = %q, want %q", tc.flag, tc.fallback, got, tc.want)
			}
		})
	}
}

// TestResolveCompressIgnoresEnvironment pins the project rule that an IMEX_*
// variable exists only when explicitly sanctioned. IMEX_COMPRESS is not one of
// them: even if it is present in the environment it must not change resolution.
func TestResolveCompressIgnoresEnvironment(t *testing.T) {
	t.Setenv("IMEX_COMPRESS", "zstd")
	if got := resolveCompress("", "none"); got != "none" {
		t.Errorf("export fallback with IMEX_COMPRESS=zstd = %q, want none", got)
	}
	if got := resolveCompress("", ""); got != "" {
		t.Errorf("import fallback with IMEX_COMPRESS=zstd = %q, want auto (empty)", got)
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

func TestCompressionsEnum(t *testing.T) {
	got := strings.Join(config.Compressions(), ",")
	if got != "none,zstd" {
		t.Errorf("Compressions() = %q, want \"none,zstd\"", got)
	}
}
