package backend

import (
	"errors"
	"strings"
	"testing"

	mssql "github.com/microsoft/go-mssqldb"
)

func TestMSSQLEngineRegistration(t *testing.T) {
	b, err := Get(EngineMSSQL)
	if err != nil {
		t.Fatalf("Get(mssql): %v", err)
	}
	if b.Engine() != EngineMSSQL {
		t.Fatalf("Engine() = %q, want mssql", b.Engine())
	}
	if b.DefaultPort() != 1433 {
		t.Fatalf("DefaultPort() = %d, want 1433", b.DefaultPort())
	}
	for _, alias := range []string{"MSSQL", " sqlserver ", "SQLSRV"} {
		e, err := Parse(alias)
		if err != nil || e != EngineMSSQL {
			t.Fatalf("Parse(%q) = %q, %v; want mssql", alias, e, err)
		}
	}
}

func TestMSSQLQuoteIdent(t *testing.T) {
	b := sqlserverBackend{}
	cases := map[string]string{
		"users":   "[users]",
		"a b":     "[a b]",
		"a]b":     "[a]]b]",
		"sel.ect": "[sel.ect]",
	}
	for in, want := range cases {
		if got := b.QuoteIdent(in); got != want {
			t.Errorf("QuoteIdent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMSSQLValueGroups(t *testing.T) {
	b := sqlserverBackend{}
	if got, want := b.ValueGroups(2, 3), "(?,?,?),(?,?,?)"; got != want {
		t.Errorf("ValueGroups(2,3) = %q, want %q", got, want)
	}
	if got := b.ValueGroups(0, 3); got != "" {
		t.Errorf("ValueGroups(0,3) = %q, want empty", got)
	}
	if got, want := b.PlaceholderList(0, 3), "?,?,?"; got != want {
		t.Errorf("PlaceholderList = %q, want %q", got, want)
	}
}

func TestMSSQLBatchRowCap(t *testing.T) {
	b := sqlserverBackend{}
	rows, limit := b.BatchRowCap(37)
	if limit != mssqlMaxParams {
		t.Errorf("limit = %d, want %d", limit, mssqlMaxParams)
	}
	if rows != mssqlMaxParams/37 {
		t.Errorf("rows = %d, want %d", rows, mssqlMaxParams/37)
	}
	if r, _ := b.BatchRowCap(3000); r != 1 {
		t.Errorf("BatchRowCap(3000) rows = %d, want 1", r)
	}
}

func TestMSSQLTypeClassification(t *testing.T) {
	cases := []struct {
		typeName string
		kind     int
		binary   bool
	}{
		{"int", 1, false},
		{"bigint", 1, false},
		{"decimal", 1, false},
		{"money", 1, false},
		{"float", 1, false},
		{"date", 2, false},
		{"datetime2", 4, false},
		{"datetimeoffset", 4, false},
		{"bit", 1, false},
		{"nvarchar", 0, false},
		// go-mssqldb scans a GUID as raw 16 bytes; route it through the hex-blob
		// path so DEL/Parquet carry it losslessly (KindUnknown text would corrupt it).
		{"uniqueidentifier", 0, true},
		{"varbinary", 0, true},
		{"varbinary(max)", 0, true},
		{"image", 0, true},
		// SQL Server `timestamp` is a binary rowversion synonym, not a time type.
		{"timestamp", 0, true},
	}
	for _, tc := range cases {
		gotKind := int(classifyMSSQLType(tc.typeName))
		if gotKind != tc.kind {
			t.Errorf("classifyMSSQLType(%q) = %d, want %d", tc.typeName, gotKind, tc.kind)
		}
		if got := isMSSQLBinaryType(tc.typeName); got != tc.binary {
			t.Errorf("isMSSQLBinaryType(%q) = %v, want %v", tc.typeName, got, tc.binary)
		}
	}
}

func TestMSSQLRefusals(t *testing.T) {
	b := sqlserverBackend{}
	// Phase-one capability surface: DEL/Parquet + insert/replace + list only.
	checks := []struct {
		cmd      Command
		opts     RunOptions
		refused  bool
		contains string
	}{
		{CmdExport, RunOptions{Format: "sql"}, true, "--format sql"},
		{CmdExport, RunOptions{Format: "del", NoHexBlob: true}, true, "--blob-encoding raw"},
		{CmdExport, RunOptions{Format: "del", Threads: 4}, true, "--threads greater than 1"},
		{CmdExport, RunOptions{Format: "del"}, false, ""},
		{CmdImport, RunOptions{Format: "parquet", Mode: "insert"}, false, ""},
		{CmdImport, RunOptions{Format: "del", Mode: "truncate"}, false, ""},
		{CmdImport, RunOptions{Format: "del", Mode: "insert_update"}, true, "--mode insert_update"},
		{CmdImport, RunOptions{Format: "sql", Mode: "insert"}, true, "--format sql"},
		{CmdList, RunOptions{Object: "events"}, true, "list events"},
		{CmdList, RunOptions{Object: "tables"}, false, ""},
		{CmdShow, RunOptions{ShowKind: "tab"}, true, "show"},
	}
	for _, c := range checks {
		rules := b.Refusals(c.cmd)
		refused := false
		label := ""
		for _, r := range rules {
			if r.Applies(c.opts) {
				refused = true
				label = r.Option(c.opts)
			}
		}
		if refused != c.refused {
			t.Errorf("Refusals(%v, %+v) refused=%v, want %v", c.cmd, c.opts, refused, c.refused)
		}
		if c.contains != "" && !strings.Contains(label, c.contains) {
			t.Errorf("refusal label %q does not contain %q", label, c.contains)
		}
	}
}

func TestMSSQLTransientError(t *testing.T) {
	b := sqlserverBackend{}
	transient, decided := b.TransientError(mssql.Error{Number: 1205})
	if !transient || !decided {
		t.Errorf("deadlock 1205: transient=%v decided=%v, want true/true", transient, decided)
	}
	transient, decided = b.TransientError(mssql.Error{Number: 2627})
	if transient || !decided {
		t.Errorf("duplicate 2627: transient=%v decided=%v, want false/true", transient, decided)
	}
	transient, decided = b.TransientError(errors.New("socket EOF"))
	if transient || decided {
		t.Errorf("generic error: transient=%v decided=%v, want false/false", transient, decided)
	}
}

func TestMSSQLCellFixupsPassthrough(t *testing.T) {
	// A value the driver already spelled the T-SQL way passes through untouched.
	f := mssqlTimeText("2006-01-02")
	in := []byte("not-a-timestamp")
	if got := f(in); string(got) != string(in) {
		t.Errorf("mssqlTimeText passthrough = %q, want %q", got, in)
	}
}

func TestMSSQLNoCGOContract(t *testing.T) {
	// The connector this engine uses must be the query-text-processing one, so
	// the importer's `?` markers are rewritten to @pN by the driver. This is a
	// compile-time assertion that the dependency is the pure-Go driver.
	_ = mssql.NewConnectorWithProcessQueryText
}

// TestMSSQLCatalogArity pins the two-leading-placeholder contract every
// catalogue probe must honour: the importer/exporter bind (database, table)
// before any per-column arguments. A bare DB_NAME()/OBJECT_ID() inlining that
// drops the database placeholder makes every such call fail with an argument
// count mismatch — found on the live SQL Server 2022 bed.
func TestMSSQLCatalogArity(t *testing.T) {
	b := sqlserverBackend{}
	if n := strings.Count(b.TableExistsSQL(), "?"); n != 2 {
		t.Errorf("TableExistsSQL has %d placeholders, want 2", n)
	}
	if n := strings.Count(b.ColumnListSQL(), "?"); n != 2 {
		t.Errorf("ColumnListSQL has %d placeholders, want 2", n)
	}
	if n := strings.Count(b.TargetColumnCheckSQL(3), "?"); n != 5 {
		t.Errorf("TargetColumnCheckSQL(3) has %d placeholders, want 5", n)
	}
	if n := strings.Count(b.ColumnTypesSQL(3), "?"); n != 5 {
		t.Errorf("ColumnTypesSQL(3) has %d placeholders, want 5", n)
	}
	for name, sql := range map[string]string{
		"generated": b.GeneratedColumnsSQL(),
		"unique":    b.UniqueKeyColumnsSQL(),
		"uniqueIdx": b.UniqueKeyIndexColumnsSQL(),
	} {
		if n := strings.Count(sql, "?"); n != 2 {
			t.Errorf("%s SQL has %d placeholders, want 2", name, n)
		}
	}
}

// TestMSSQLBinaryNullAsBytes pins the driver-specific NULL form discovered on
// the live bed: go-mssqldb declares a bare nil as nvarchar(1), which SQL Server
// refuses into a varbinary/uniqueidentifier column, so mssql alone needs a
// typed []byte(nil). Every other engine must stay on the bare-nil path.
func TestMSSQLBinaryNullAsBytes(t *testing.T) {
	if !(sqlserverBackend{}).BinaryNullAsBytes() {
		t.Error("mssql BinaryNullAsBytes = false, want true")
	}
	if (mysqlBackend{}).BinaryNullAsBytes() || (postgresBackend{}).BinaryNullAsBytes() ||
		(damengBackend{}).BinaryNullAsBytes() || (gaussBackend{}).BinaryNullAsBytes() {
		t.Error("a non-mssql engine answered true for BinaryNullAsBytes; that changes its NULL binding")
	}
}
