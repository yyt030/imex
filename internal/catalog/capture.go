package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/list"
	"github.com/imex/internal/show"
)

// CaptureOptions controls one snapshot capture.
type CaptureOptions struct {
	Engine string   // resolved engine word
	Schema string   // database/schema to capture; empty means the connection default
	Kinds  []string // list object names to capture; empty means all enumerable kinds
	Source string   // advisory label stored in Meta
}

// volatileAttrs are per-object attributes that change on ordinary server
// activity (row counts, sizes, last execution time) and are NOT schema drift.
// They are still captured but excluded from attribute comparison. Schema/database
// columns are excluded because they are carried in Object.Schema already.
var volatileAttrs = map[string]bool{
	"database": true, "schema": true,
	"rows": true, "data_length": true, "index_length": true,
	"last_executed": true, "execute_at": true,
}

// defaultKinds are the enumerable object classes captured when --kinds is not
// given, in stable order. "columns" and "indexes" are per-table and excluded;
// their content is already reflected in a table's definition. "databases" and
// "schemas" are namespace layers, not objects with definitions.
var defaultKinds = []string{
	list.ObjectTables, list.ObjectViews, list.ObjectTriggers,
	list.ObjectRoutines, list.ObjectEvents,
}

// captureMapping maps a list object class to the show kind used to read each
// object's definition. Routines are special: their list row carries a "type"
// column that selects procedure vs function, handled in captureRoutines.
var captureMapping = map[string]show.Kind{
	list.ObjectTables:   {Short: "tab", Full: "table"},
	list.ObjectViews:    {Short: "vws", Full: "view"},
	list.ObjectTriggers: {Short: "trg", Full: "trigger"},
	list.ObjectEvents:   {Short: "evt", Full: "event"},
}

// Capture enumerates the selected object classes on db and reads each object's
// server definition, returning a snapshot ready to Write. Objects a kind cannot
// define on this engine are skipped (recorded in the returned skipped list)
// rather than failing the whole capture, so one unsupported class does not hide
// the rest of the database.
func Capture(ctx context.Context, db *sql.DB, opts CaptureOptions) (*Snapshot, []string, error) {
	be := backend.Must(backend.Normalize(opts.Engine))
	kinds := opts.Kinds
	if len(kinds) == 0 {
		kinds = defaultKinds
	}

	snap := &Snapshot{
		Meta: Meta{
			Engine: string(be.Engine()),
			Schema: opts.Schema,
			Source: opts.Source,
			Kinds:  append([]string(nil), kinds...),
		},
	}
	var skipped []string
	seen := map[string]bool{}

	for _, class := range kinds {
		class = strings.TrimSpace(class)
		if class == "" {
			continue
		}
		if class == list.ObjectRoutines {
			objs, skip, err := captureRoutines(ctx, db, be, opts.Schema)
			if err != nil {
				return nil, nil, err
			}
			skipped = append(skipped, skip...)
			for _, o := range objs {
				if !seen[o.Key()] {
					seen[o.Key()] = true
					snap.Objects = append(snap.Objects, o)
				}
			}
			continue
		}
		kind, ok := captureMapping[class]
		if !ok {
			return nil, nil, errors.Errorf("catalog: unsupported object kind %q (expected one of %s)",
				class, strings.Join(defaultKinds, ", "))
		}
		// Skip a class the engine cannot define at all, with the show refusal
		// as the reason. enumerateObjects still runs first so the operator sees
		// the class name in the skipped list only when there was something to
		// skip? No — check capability up front via ShowDefinition support probe.
		if _, _, _, supported := be.ShowDefinition(kind.Full, opts.Schema, "__probe__"); !supported {
			skipped = append(skipped, class)
			continue
		}
		objs, err := captureKind(ctx, db, be, class, kind, opts.Schema)
		if err != nil {
			return nil, nil, err
		}
		for _, o := range objs {
			if !seen[o.Key()] {
				seen[o.Key()] = true
				snap.Objects = append(snap.Objects, o)
			}
		}
	}
	return snap, skipped, nil
}

// captureKind enumerates one list class and reads each object's definition.
func captureKind(ctx context.Context, db *sql.DB, be backend.Backend, class string, kind show.Kind, schema string) ([]Object, error) {
	lcfg := config.NewListConfig()
	lcfg.Engine = string(be.Engine())
	lcfg.Object = class
	lcfg.Database = schema
	lcfg.Type = "base" // tables: capture base tables only (views are their own class)
	query, args, columns, err := list.BuildQuery(lcfg)
	if err != nil {
		return nil, errors.Wrapf(err, "catalog: build %s query", class)
	}
	common.LogInteractionSQL(query, args...)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, errors.Wrapf(err, "catalog: enumerate %s", class)
	}
	defer rows.Close()

	type rowInfo struct {
		schema string
		name   string
		attrs  map[string]string
	}
	var infos []rowInfo
	for rows.Next() {
		vals := make([]sql.NullString, len(columns))
		dest := make([]any, len(columns))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, errors.Wrapf(err, "catalog: scan %s", class)
		}
		text := make([]string, len(vals))
		for i, v := range vals {
			if v.Valid {
				text[i] = v.String
			}
		}
		if len(text) < 2 || strings.TrimSpace(text[1]) == "" {
			continue
		}
		attrs := map[string]string{}
		for i, col := range columns {
			if volatileAttrs[col] || i < 2 {
				continue
			}
			attrs[col] = text[i]
		}
		infos = append(infos, rowInfo{schema: text[0], name: text[1], attrs: attrs})
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrapf(err, "catalog: iterate %s", class)
	}

	objs := make([]Object, 0, len(infos))
	for _, info := range infos {
		objSchema := info.schema
		if objSchema == "" {
			objSchema = schema
		}
		def, err := readDefinition(ctx, db, be, kind, objSchema, info.name)
		if err != nil {
			return nil, errors.Wrapf(err, "catalog: read %s definition for %s.%s", class, objSchema, info.name)
		}
		objs = append(objs, Object{
			Kind:       kind.Full,
			Schema:     objSchema,
			Name:       info.name,
			Attrs:      info.attrs,
			Definition: def,
			DefSHA256:  DefHash(def),
		})
	}
	return objs, nil
}

// captureRoutines enumerates routines and splits each into a procedure or
// function object according to its "type" attribute column.
func captureRoutines(ctx context.Context, db *sql.DB, be backend.Backend, schema string) ([]Object, []string, error) {
	var skipped []string
	kinds := []struct {
		word string
		kind show.Kind
	}{
		{"procedure", show.Kind{Short: "prc", Full: "procedure"}},
		{"function", show.Kind{Short: "fcn", Full: "function"}},
	}
	var out []Object
	for _, k := range kinds {
		if _, _, _, supported := be.ShowDefinition(k.kind.Full, schema, "__probe__"); !supported {
			skipped = append(skipped, "routines/"+k.word)
			continue
		}
		lcfg := config.NewListConfig()
		lcfg.Engine = string(be.Engine())
		lcfg.Object = list.ObjectRoutines
		lcfg.Database = schema
		lcfg.Type = k.word
		query, args, columns, err := list.BuildQuery(lcfg)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "catalog: build routine %s query", k.word)
		}
		common.LogInteractionSQL(query, args...)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "catalog: enumerate routine %s", k.word)
		}
		type rowInfo struct {
			schema string
			name   string
			attrs  map[string]string
		}
		var infos []rowInfo
		for rows.Next() {
			vals := make([]sql.NullString, len(columns))
			dest := make([]any, len(columns))
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, nil, errors.Wrapf(err, "catalog: scan routine %s", k.word)
			}
			text := make([]string, len(vals))
			for i, v := range vals {
				if v.Valid {
					text[i] = v.String
				}
			}
			if len(text) < 2 || strings.TrimSpace(text[1]) == "" {
				continue
			}
			attrs := map[string]string{}
			for i, col := range columns {
				if volatileAttrs[col] || i < 2 {
					continue
				}
				attrs[col] = text[i]
			}
			infos = append(infos, rowInfo{schema: text[0], name: text[1], attrs: attrs})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, nil, errors.Wrapf(err, "catalog: iterate routine %s", k.word)
		}
		rows.Close()

		for _, info := range infos {
			objSchema := info.schema
			if objSchema == "" {
				objSchema = schema
			}
			def, err := readDefinition(ctx, db, be, k.kind, objSchema, info.name)
			if err != nil {
				return nil, nil, errors.Wrapf(err, "catalog: read %s definition for %s.%s", k.word, objSchema, info.name)
			}
			out = append(out, Object{
				Kind:       k.kind.Full,
				Schema:     objSchema,
				Name:       info.name,
				Attrs:      info.attrs,
				Definition: def,
				DefSHA256:  DefHash(def),
			})
		}
	}
	return out, skipped, nil
}

// readDefinition reads one object's verbatim definition via show.Run, the same
// path `imex show <kind>` uses. show.Run always appends exactly one semicolon
// and newline, which is the canonical form stored in the snapshot.
func readDefinition(ctx context.Context, db *sql.DB, be backend.Backend, kind show.Kind, schema, name string) (string, error) {
	sc := &config.ShowConfig{
		Config:     config.Config{Database: schema},
		Schema:     schema,
		Object:     name,
		SQLDialect: string(config.SQLDialectAuto),
	}
	var b bytes.Buffer
	if _, err := show.Run(ctx, db, be, kind, sc, &b); err != nil {
		return "", err
	}
	return b.String(), nil
}

// KindNames returns the default capture kinds, for help text.
func KindNames() []string {
	return append([]string(nil), defaultKinds...)
}
