package compare

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
)

// This file implements `imex compare variables`: read every server-level
// variable from two live databases and report where they differ. It follows the
// same shape as the rest of the compare package: a query per engine, a reader
// that normalises into a plain value, a pure comparison function that can be
// unit-tested without a database, and a plain-text renderer.
//
// Comparison is deliberately literal — no variable is ignored and no value is
// normalised. Two values differ unless their text is byte-equal. The operator
// asked for a faithful inventory of the gap, not a forgiving one, because a
// variable that "looks the same" across two engines can still change behaviour.

// Variable is one server variable: a name and its value as the engine reports
// it. Values are kept as text; every engine's variable map is rendered to text
// by the reader, so a numeric setting on one side and a text setting on the
// other still compare on their visible form.
type Variable struct {
	Name  string
	Value string
}

// VariablesQuery answers the statement that lists all server-level variables
// for one engine, plus the two scan targets' expected shape. It is a package
// function rather than a Backend method because the read itself is a compare
// concern (contract face ⑤: a new statement emitted only by this command).
//
// The engines expose their settings through different catalogues:
//   - MySQL/MariaDB/OceanBase: SHOW GLOBAL VARIABLES -> Variable_name, Value
//   - PostgreSQL/GaussDB:      pg_settings           -> name, setting
//   - Dameng DM8:              V$PARAMETER           -> name, value
//   - SQL Server:              sys.configurations    -> name, value_in_use
//
// Every statement yields exactly two text columns in (name, value) order.
func VariablesQuery(engine string) (string, error) {
	switch normaliseEngine(engine) {
	case string(backend.EngineMySQL):
		return "SHOW GLOBAL VARIABLES", nil
	case string(backend.EnginePG), string(backend.EngineGauss):
		return "SELECT name, setting FROM pg_settings", nil
	case string(backend.EngineDM):
		return "SELECT name, value FROM v$parameter", nil
	case string(backend.EngineMSSQL):
		return "SELECT name, CAST(value_in_use AS NVARCHAR(4000)) FROM sys.configurations", nil
	default:
		return "", errors.Errorf("unsupported engine %q for variables comparison", engine)
	}
}

// ReadVariables runs the engine's variable query and returns the variables as
// a name-sorted slice. Values are scanned through sql.RawBytes so every engine's
// text (including NULL) survives without type coercion: a NULL value becomes an
// empty string, matching how a missing setting reads elsewhere in the tool.
func ReadVariables(ctx context.Context, db *sql.DB, engine string) ([]Variable, error) {
	query, err := VariablesQuery(engine)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to read variables (%s)", query)
	}
	defer rows.Close()

	var out []Variable
	for rows.Next() {
		var nameRaw, valueRaw sql.RawBytes
		if err := rows.Scan(&nameRaw, &valueRaw); err != nil {
			return nil, errors.Wrap(err, "failed to scan variable row")
		}
		out = append(out, Variable{Name: string(nameRaw), Value: string(valueRaw)})
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "failed reading variable rows")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// VariablesComparison is the outcome of comparing two variable inventories.
// Fields holds only differences; SameFields holds matches for --show-same.
// Same is true only when both sides have identical name/value sets.
type VariablesComparison struct {
	Left       []Variable
	Right      []Variable
	Fields     []VariableField
	SameFields []VariableField
	Same       bool
	Counts     struct {
		Same      int
		LeftOnly  int
		RightOnly int
		ValueDiff int
	}
}

// VariableField is one reported row. Kind is "left-only", "right-only",
// "value" or "same"; Left/Right are the values (empty for a side that lacks
// the variable, with Kind making the absence explicit).
type VariableField struct {
	Kind  string
	Name  string
	Left  string
	Right string
}

// CompareVariables compares two name-sorted variable slices. Variables are
// paired by exact name (byte-equal); a variable present on only one side is its
// own field. Nothing is ignored and nothing is normalised. Pure: no DB, so the
// rules are unit-testable with hand-built inventories.
func CompareVariables(left, right []Variable) VariablesComparison {
	c := VariablesComparison{Left: left, Right: right, Same: true}
	li, ri := 0, 0
	for li < len(left) || ri < len(right) {
		switch {
		case ri >= len(right) || (li < len(left) && left[li].Name < right[ri].Name):
			c.add(VariableField{Kind: "left-only", Name: left[li].Name, Left: left[li].Value})
			li++
		case li >= len(left) || right[ri].Name < left[li].Name:
			c.add(VariableField{Kind: "right-only", Name: right[ri].Name, Right: right[ri].Value})
			ri++
		default: // names equal
			if left[li].Value == right[ri].Value {
				c.addSame(VariableField{Kind: "same", Name: left[li].Name,
					Left: left[li].Value, Right: right[ri].Value})
			} else {
				c.add(VariableField{Kind: "value", Name: left[li].Name,
					Left: left[li].Value, Right: right[ri].Value})
			}
			li++
			ri++
		}
	}
	return c
}

func (c *VariablesComparison) add(f VariableField) {
	c.Fields = append(c.Fields, f)
	c.Same = false
	switch f.Kind {
	case "left-only":
		c.Counts.LeftOnly++
	case "right-only":
		c.Counts.RightOnly++
	case "value":
		c.Counts.ValueDiff++
	}
}

func (c *VariablesComparison) addSame(f VariableField) {
	c.SameFields = append(c.SameFields, f)
	c.Counts.Same++
}

// RenderVariables writes a plain-text variable diff report, matching the
// layout of the other compare renderers: a header naming both sides, an aligned
// table (status, variable, left, right), and a one-line summary. By default
// only differences are listed; showSame adds matching variables.
func RenderVariables(w io.Writer, leftEngine, rightEngine string, c VariablesComparison, showSame bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "compare variables %s  vs  %s\n", leftEngine, rightEngine)
	b.WriteString("\n")

	rows := append([]VariableField(nil), c.Fields...)
	if showSame {
		rows = append(rows, c.SameFields...)
	}
	if len(rows) == 0 {
		b.WriteString("No differences.\n")
	} else {
		const maxCell = 60
		type vline [4]string // status, name, left, right
		lines := make([]vline, 0, len(rows))
		width := [4]int{}
		for _, row := range rows {
			cells := vline{kindLabel(row.Kind), row.Name,
				abbreviate(row.Left, maxCell), abbreviate(row.Right, maxCell)}
			for j, v := range cells {
				if n := len([]rune(v)); n > width[j] {
					width[j] = n
				}
			}
			lines = append(lines, cells)
		}
		heads := vline{"STATUS", "VARIABLE", "LEFT", "RIGHT"}
		for j, v := range heads {
			if n := len([]rune(v)); n > width[j] {
				width[j] = n
			}
		}
		writeVariableRow(&b, width, heads)
		var sep vline
		for j, n := range width {
			sep[j] = strings.Repeat("-", n)
		}
		writeVariableRow(&b, width, sep)
		for _, l := range lines {
			writeVariableRow(&b, width, l)
		}
	}

	fmt.Fprintf(&b, "\nSummary: %d same, %d left-only, %d right-only, %d differing values.",
		c.Counts.Same, c.Counts.LeftOnly, c.Counts.RightOnly, c.Counts.ValueDiff)
	if c.Same {
		b.WriteString("  Variables match.")
	} else {
		b.WriteString("  Variables differ.")
	}
	b.WriteString("\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeVariableRow(b *strings.Builder, width [4]int, cells [4]string) {
	for i, c := range cells {
		if i > 0 {
			b.WriteString("  ")
		}
		b.WriteString(c)
		if pad := width[i] - len([]rune(c)); pad > 0 && i < 3 {
			b.WriteString(strings.Repeat(" ", pad))
		}
	}
	b.WriteString("\n")
}

func kindLabel(kind string) string {
	switch kind {
	case "left-only":
		return "LEFT ONLY"
	case "right-only":
		return "RIGHT ONLY"
	case "value":
		return "DIFF"
	default:
		return "same"
	}
}
