package list

import (
	"strings"
	"testing"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/config"
)

func TestBuildOutlineQueryOceanBase4x(t *testing.T) {
	cfg := config.NewListConfig()
	cfg.Object = ObjectOutlines
	query, args, columns, err := BuildOutlineQuery(backend.EngineMySQL, cfg, config.FlavorOceanBase4)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "FROM oceanbase.DBA_OB_OUTLINES") || strings.Contains(query, "WHERE") {
		t.Fatalf("unexpected unfiltered query: %s", query)
	}
	if len(args) != 0 || len(columns) != 7 {
		t.Fatalf("args = %v, columns = %v", args, columns)
	}

	cfg.Database = "perf_skew"
	cfg.Pattern = "otl_%"
	query, args, _, err = BuildOutlineQuery(backend.EngineMySQL, cfg, config.FlavorOceanBase4)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT OUTLINE_NAME, DATABASE_NAME, VISIBLE_SIGNATURE, SQL_ID, OUTLINE_CONTENT, CREATE_TIME, MODIFY_TIME" +
		" FROM oceanbase.DBA_OB_OUTLINES WHERE DATABASE_NAME = ? AND OUTLINE_NAME LIKE ?" +
		" ORDER BY DATABASE_NAME, OUTLINE_NAME"
	if query != want {
		t.Errorf("query = %q, want %q", query, want)
	}
	if len(args) != 2 || args[0] != "perf_skew" || args[1] != "otl_%" {
		t.Errorf("args = %v", args)
	}
}

func TestBuildOutlineQueryOceanBase3x(t *testing.T) {
	cfg := config.NewListConfig()
	cfg.Object = ObjectOutlines
	query, args, columns, err := BuildOutlineQuery(backend.EngineMySQL, cfg, config.FlavorOceanBase3)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT OUTLINE_NAME, DATABASE_NAME, VISIBLE_SIGNATURE, SQL_TEXT, OUTLINE_TARGET, OUTLINE_SQL" +
		" FROM oceanbase.gv$outline ORDER BY DATABASE_NAME, OUTLINE_NAME"
	if query != want {
		t.Errorf("query = %q, want %q", query, want)
	}
	if len(args) != 0 || len(columns) != 6 {
		t.Fatalf("args = %v, columns = %v", args, columns)
	}

	cfg.Database = "test"
	cfg.Pattern = "otl_%"
	query, args, _, err = BuildOutlineQuery(backend.EngineMySQL, cfg, config.FlavorOceanBase3)
	if err != nil {
		t.Fatal(err)
	}
	want = "SELECT OUTLINE_NAME, DATABASE_NAME, VISIBLE_SIGNATURE, SQL_TEXT, OUTLINE_TARGET, OUTLINE_SQL" +
		" FROM oceanbase.gv$outline WHERE DATABASE_NAME = ? AND OUTLINE_NAME LIKE ?" +
		" ORDER BY DATABASE_NAME, OUTLINE_NAME"
	if query != want {
		t.Errorf("query = %q, want %q", query, want)
	}
	if len(args) != 2 || args[0] != "test" || args[1] != "otl_%" {
		t.Errorf("args = %v", args)
	}
}

func TestBuildOutlineQueryGauss(t *testing.T) {
	cfg := config.NewListConfig()
	cfg.Object = ObjectOutlines
	cfg.Pattern = "outline_%"
	query, args, columns, err := BuildOutlineQuery(backend.EngineGauss, cfg, config.FlavorMySQL)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT outline_name, sql_hash, plan_hash, outline_version, create_time, outline" +
		" FROM dbms_om.sql_outline WHERE outline_name LIKE $1 ORDER BY outline_name"
	if query != want {
		t.Errorf("query = %q, want %q", query, want)
	}
	if len(args) != 1 || args[0] != "outline_%" || len(columns) != 6 {
		t.Errorf("args = %v, columns = %v", args, columns)
	}
}

func TestBuildOutlineQueryRejectsUnsupportedEngines(t *testing.T) {
	cfg := config.NewListConfig()
	cfg.Object = ObjectOutlines
	for _, tc := range []struct {
		engine backend.Engine
		flavor config.Flavor
	}{
		{backend.EngineMySQL, config.FlavorMySQL}, // plain MySQL: no outline catalog view
		{backend.EnginePG, config.FlavorMySQL},
		{backend.EngineDM, config.FlavorMySQL},
		{backend.EngineMSSQL, config.FlavorMySQL},
	} {
		if _, _, _, err := BuildOutlineQuery(tc.engine, cfg, tc.flavor); err == nil {
			t.Errorf("engine %s (flavor=%v): expected refusal", tc.engine, tc.flavor)
		}
	}
}

func TestOutlineAliasAndOrder(t *testing.T) {
	if got := ShortName(ObjectOutlines); got != "otl" {
		t.Errorf("ShortName(outlines) = %q, want otl", got)
	}
	all := Objects()
	if all[len(all)-1] != ObjectOutlines {
		t.Errorf("outlines must be last in Objects(), got %v", all)
	}
}
