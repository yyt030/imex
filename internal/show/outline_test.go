package show

import (
	"testing"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/config"
)

func TestOutlineQuery(t *testing.T) {
	cases := []struct {
		name     string
		engine   backend.Engine
		flavor   config.Flavor
		schema   string
		want     string
		wantArgs []any
	}{
		{
			name: "oceanbase unqualified", engine: backend.EngineMySQL, flavor: config.FlavorOceanBase4,
			want:     "SELECT OUTLINE_SQL, OUTLINE_CONTENT FROM oceanbase.DBA_OB_OUTLINES WHERE OUTLINE_NAME = ?",
			wantArgs: []any{"otl_1"},
		},
		{
			name: "oceanbase qualified", engine: backend.EngineMySQL, flavor: config.FlavorOceanBase4, schema: "perf_skew",
			want:     "SELECT OUTLINE_SQL, OUTLINE_CONTENT FROM oceanbase.DBA_OB_OUTLINES WHERE OUTLINE_NAME = ? AND DATABASE_NAME = ?",
			wantArgs: []any{"otl_1", "perf_skew"},
		},
		{
			name: "oceanbase 3.x unqualified", engine: backend.EngineMySQL, flavor: config.FlavorOceanBase3,
			want:     "SELECT OUTLINE_SQL FROM oceanbase.gv$outline WHERE OUTLINE_NAME = ?",
			wantArgs: []any{"otl_1"},
		},
		{
			name: "oceanbase 3.x qualified", engine: backend.EngineMySQL, flavor: config.FlavorOceanBase3, schema: "test",
			want:     "SELECT OUTLINE_SQL FROM oceanbase.gv$outline WHERE OUTLINE_NAME = ? AND DATABASE_NAME = ?",
			wantArgs: []any{"otl_1", "test"},
		},
		{
			name: "gauss", engine: backend.EngineGauss,
			want:     "SELECT outline FROM dbms_om.sql_outline WHERE outline_name = $1",
			wantArgs: []any{"outline_1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.ShowConfig{Schema: tc.schema, Object: "otl_1", Flavor: tc.flavor}
			if tc.engine == backend.EngineGauss {
				cfg.Object = "outline_1"
			}
			got, args, err := outlineQuery(backend.Must(tc.engine), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("query = %q, want %q", got, tc.want)
			}
			if len(args) != len(tc.wantArgs) {
				t.Fatalf("args = %v, want %v", args, tc.wantArgs)
			}
			for i := range args {
				if args[i] != tc.wantArgs[i] {
					t.Errorf("arg %d = %v, want %v", i, args[i], tc.wantArgs[i])
				}
			}
		})
	}
	// Plain MySQL, PG, DM and MSSQL must never receive OceanBase/Gauss SQL.
	for _, e := range []backend.Engine{backend.EngineMySQL, backend.EnginePG, backend.EngineDM, backend.EngineMSSQL} {
		cfg := &config.ShowConfig{Object: "otl_1"}
		if _, _, err := outlineQuery(backend.Must(e), cfg); err == nil {
			t.Errorf("engine %s must refuse outlineQuery", e)
		}
	}
}
