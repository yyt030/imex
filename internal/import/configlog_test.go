package _import

import (
	"testing"

	"github.com/imex/internal/config"
)

// configKeys lists the field names of a resolved configuration record, and fails
// the test if the pairs are not pairs: a record with an odd number of arguments is
// a record slog will report as malformed.
func configKeys(t *testing.T, args []interface{}) map[string]interface{} {
	t.Helper()
	if len(args)%2 != 0 {
		t.Fatalf("configuration record has %d arguments, which is not a whole number of key/value pairs", len(args))
	}
	out := make(map[string]interface{}, len(args)/2)
	for i := 0; i < len(args); i += 2 {
		key, ok := args[i].(string)
		if !ok {
			t.Fatalf("argument %d of the configuration record is %T, want a key string", i, args[i])
		}
		if _, dup := out[key]; dup {
			t.Errorf("configuration record prints %q twice", key)
		}
		out[key] = args[i+1]
	}
	return out
}

// delLayoutKeys are the fields only a DEL input reader has use for; alwaysKeys are
// the fields every format is given, including the ones an import applies to the
// row stream rather than to a file.
var (
	delLayoutKeys = []string{
		"char_del", "col_del", "row_del", "escape",
		"timestamp_fmt", "date_fmt", "no_col_names",
	}
	alwaysKeys = []string{
		"host", "port", "user", "database",
		// --compress is one option for every format. For DEL/SQL it is the file
		// decoder; for Parquet it is accepted but noted as footer-decoded.
		"input", "bytes", "format", "compress", "table", "columns", "mode",
		"skip_count", "row_count", "commit_count",
		"threads", "batch_size", "pipeline_buffer", "statement_size",
		"default_charset",
		"log_level", "progress_interval",
	}
)

func TestImportConfigRecordIsFilteredByFormat(t *testing.T) {
	for _, format := range []string{config.FormatDel, config.FormatSQL, config.FormatParquet} {
		cfg := config.NewImportConfig()
		cfg.Format = format
		keys := configKeys(t, importConfigFields(cfg))

		for _, want := range alwaysKeys {
			if _, ok := keys[want]; !ok {
				t.Errorf("--format %s record is missing %q, which every input format goes through", format, want)
			}
		}
		if got := keys["format"]; got != format {
			t.Errorf("--format %s record reports format=%v", format, got)
		}

		for _, field := range delLayoutKeys {
			_, present := keys[field]
			if want := format == config.FormatDel; present != want {
				t.Errorf("--format %s record carries DEL field %q: present=%v", format, field, present)
			}
		}
	}
}

// TestCompressLogValue pins how the single --compress option is reported. On a
// DEL/SQL import an explicit codec prints verbatim and an empty value prints
// "auto"; on a Parquet import the value is accepted at the CLI but ignored at the
// file boundary, so the record says the codec comes from the footer.
func TestCompressLogValue(t *testing.T) {
	cases := []struct {
		value, format, want string
	}{
		{"", config.FormatDel, "auto"},
		{config.CompressionSnappy, config.FormatSQL, config.CompressionSnappy},
		{config.CompressionZstd, config.FormatDel, config.CompressionZstd},
		{"", config.FormatParquet, "auto (Parquet codec from footer)"},
		{config.CompressionNone, config.FormatParquet, "auto (Parquet codec from footer)"},
		{config.CompressionSnappy, config.FormatParquet, "snappy (ignored: Parquet codec from footer)"},
	}
	for _, tc := range cases {
		if got := compressLogValue(tc.value, tc.format); got != tc.want {
			t.Errorf("compressLogValue(%q,%q) = %q, want %q", tc.value, tc.format, got, tc.want)
		}
	}
}

// TestImportStatementSizeIsAlwaysReported keeps the option added for the importer
// visible for every input format: it bounds the statements this command builds,
// not the file it reads, so filtering it by format would hide a value that is in
// effect for a SQL or Parquet import as well.
func TestImportStatementSizeIsAlwaysReported(t *testing.T) {
	for _, format := range []string{config.FormatDel, config.FormatSQL, config.FormatParquet} {
		cfg := config.NewImportConfig()
		cfg.Format = format
		cfg.StatementSize = 65536
		keys := configKeys(t, importConfigFields(cfg))
		if keys["statement_size"] != 65536 {
			t.Errorf("--format %s record reports statement_size=%v, want 65536", format, keys["statement_size"])
		}
	}
}

// TestImportConfigRecordCarriesDateFmtAndLiteralModes names the regression on the
// missing side: --date-fmt is read by the DEL reader, but the record never printed
// it, so a run that moved it looked indistinguishable from one that did not. Both
// "read the value as it appears" modes now show as an empty value of the option
// that selects them: char_del "" (was --no-char-del) and escape "" (was
// --no-escape).
func TestImportConfigRecordCarriesDateFmtAndLiteralModes(t *testing.T) {
	cfg := config.NewImportConfig()
	cfg.DelModifier.DateFmt = "yyyyMMdd"
	cfg.DelModifier.Escape = ""
	cfg.DelModifier.CharDel = ""

	keys := configKeys(t, importConfigFields(cfg))
	for _, field := range []string{"date_fmt", "char_del", "escape"} {
		if _, ok := keys[field]; !ok {
			t.Errorf("DEL record is missing %q", field)
		}
	}
	if keys["date_fmt"] != "yyyyMMdd" {
		t.Errorf("date_fmt = %v, want the value the run was given", keys["date_fmt"])
	}
	if keys["char_del"] != "" || keys["escape"] != "" {
		t.Errorf("char_del=%q escape=%q, want both empty", keys["char_del"], keys["escape"])
	}
	for _, gone := range []string{"no_char_del", "no_escape"} {
		if _, ok := keys[gone]; ok {
			t.Errorf("the record still prints %q after the flag was folded into a delimiter value", gone)
		}
	}
}
