package sqlfuzz

import (
	"fmt"
	"math/rand"
	"strings"
)

// Generator expands a mapper statement into concrete SQL using random
// decisions for every dynamic tag. The decisions are independent of any OGNL
// semantics: an <if> is a coin flip, a <choose> picks one branch, and a
// <foreach> emits a small random number of items. This explores SQL shapes,
// not a particular Java call's behaviour.
type Generator struct {
	rng     *rand.Rand
	sampler *Sampler
	// foreachItems is the max number of items a <foreach> emits.
	foreachItems int
	// foreachItem/foreachIndex track the active <foreach> loop so #{item}
	// binds a distinct sampled value per iteration.
	foreachItem  string
	foreachIndex int
}

func NewGenerator(rng *rand.Rand, sampler *Sampler) *Generator {
	return &Generator{rng: rng, sampler: sampler, foreachItems: 5}
}

// Generate expands one statement into one concrete SELECT string.
func (g *Generator) Generate(st *Statement) (string, error) {
	if st == nil || st.Root == nil {
		return "", fmt.Errorf("empty statement")
	}
	var b strings.Builder
	if err := g.render(&b, st.Root, st.Refs, 0); err != nil {
		return "", err
	}
	sql := strings.TrimSpace(b.String())
	if sql == "" {
		return "", fmt.Errorf("statement %q generated empty SQL", st.ID)
	}
	return sql, nil
}

// render writes one node (and its children) into b.
func (g *Generator) render(b *strings.Builder, n *Node, refs map[string]*Node, depth int) error {
	if depth > 32 {
		return fmt.Errorf("mapper nesting too deep (possible recursive <include>)")
	}
	switch n.Kind {
	case "text":
		b.WriteString(n.Text)
	case "placeholder":
		b.WriteString(g.placeholderValue(n.Text))
	case "substitution":
		b.WriteString(g.substitutionValue(n.Text))
	case "include":
		refid := strings.TrimSpace(n.Attrs["refid"])
		frag, ok := refs[refid]
		if !ok {
			return fmt.Errorf("<include refid=%q> not found", refid)
		}
		return g.render(b, frag, refs, depth+1)
	case "if":
		// Random switch: emit the body about half the time.
		if g.rng.Intn(2) == 0 {
			for _, c := range n.Children {
				if err := g.render(b, c, refs, depth+1); err != nil {
					return err
				}
			}
		}
	case "choose":
		// Pick one of the <when> branches, or the <otherwise>.
		var whens, otherwise []*Node
		for _, c := range n.Children {
			switch c.Kind {
			case "when":
				whens = append(whens, c)
			case "otherwise":
				otherwise = append(otherwise, c)
			}
		}
		var picked []*Node
		if len(whens) > 0 && (g.rng.Intn(2) == 0 || len(otherwise) == 0) {
			picked = whens[g.rng.Intn(len(whens))].Children
		} else if len(otherwise) > 0 {
			picked = otherwise[0].Children
		}
		for _, c := range picked {
			if err := g.render(b, c, refs, depth+1); err != nil {
				return err
			}
		}
	case "foreach":
		return g.renderForeach(b, n, refs, depth)
	case "where":
		return g.renderTrim(b, n, refs, depth, "WHERE", "AND|OR")
	case "set":
		return g.renderTrim(b, n, refs, depth, "SET", ",")
	case "trim":
		prefix := strings.TrimSpace(n.Attrs["prefix"])
		suffix := strings.TrimSpace(n.Attrs["suffix"])
		overrides := n.Attrs["prefixOverrides"]
		if overrides == "" {
			overrides = n.Attrs["suffixOverrides"]
		}
		return g.renderTrimWith(b, n, refs, depth, prefix, suffix, overrides)
	default:
		// Unknown tags (bind, selectKey, ...) are ignored but their children
		// are still walked so nested content is not silently dropped.
		for _, c := range n.Children {
			if err := g.render(b, c, refs, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// renderForeach emits a random number of comma-separated items. #{item} inside
// each iteration is bound to a distinct sampled value so a predicate like
// "id IN (#{id})" becomes "id IN (1, 2, 3)".
func (g *Generator) renderForeach(b *strings.Builder, n *Node, refs map[string]*Node, depth int) error {
	open := n.Attrs["open"]
	close_ := n.Attrs["close"]
	sep := n.Attrs["separator"]
	if sep == "" {
		sep = ","
	}
	count := g.rng.Intn(g.foreachItems) + 1 // 1..foreachItems
	if count > 10 {
		count = 10
	}
	item := n.Attrs["item"]
	b.WriteString(strings.TrimSpace(open))
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteString(sep)
		}
		g.foreachIndex = i
		g.foreachItem = item
		for _, c := range n.Children {
			if err := g.render(b, c, refs, depth+1); err != nil {
				return err
			}
		}
	}
	g.foreachItem = ""
	b.WriteString(strings.TrimSpace(close_))
	return nil
}

// renderTrim renders <where>/<set>: emit children into a temp buffer, strip
// the leading (WHERE/SET) overrides, then add the fixed prefix if any content
// survived. This mirrors MyBatis' trimming closely enough to keep generated
// SQL valid when <if> blocks are toggled off.
func (g *Generator) renderTrim(b *strings.Builder, n *Node, refs map[string]*Node, depth int, prefix, overrides string) error {
	return g.renderTrimWith(b, n, refs, depth, prefix, "", overrides)
}

func (g *Generator) renderTrimWith(b *strings.Builder, n *Node, refs map[string]*Node, depth int, prefix, suffix, overrides string) error {
	var tmp strings.Builder
	for _, c := range n.Children {
		if err := g.render(&tmp, c, refs, depth+1); err != nil {
			return err
		}
	}
	body := strings.TrimSpace(tmp.String())
	if body == "" {
		return nil
	}
	body = stripOverrides(body, overrides)
	if body == "" {
		return nil
	}
	if prefix != "" {
		b.WriteString(prefix)
		b.WriteByte(' ')
	}
	b.WriteString(body)
	if suffix != "" {
		b.WriteByte(' ')
		b.WriteString(suffix)
	}
	return nil
}

// stripOverrides removes leading keywords (AND, OR) or a trailing comma from
// a trimmed body. It is case-insensitive and removes one occurrence, matching
// MyBatis' prefixOverrides/suffixOverrides behaviour for the common cases.
func stripOverrides(body, overrides string) string {
	for _, word := range strings.Split(overrides, "|") {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(body), strings.ToLower(word)) {
			body = strings.TrimSpace(body[len(word):])
		}
	}
	return body
}

// placeholderValue returns a concrete SQL literal for a #{...} expression.
// The expression may carry jdbcType/typeHandler after a comma; only the leading
// property name matters for choosing a sample value.
func (g *Generator) placeholderValue(expr string) string {
	name := strings.TrimSpace(strings.SplitN(expr, ",", 2)[0])
	// Honour the current <foreach> item: #{id} inside a foreach binds the
	// item's value, and we want distinct values across iterations.
	if g.foreachItem != "" && strings.EqualFold(name, g.foreachItem) {
		pool := g.sampleFor(name)
		if len(pool) > 0 {
			return g.asLiteral(name, pool[g.foreachIndex%len(pool)])
		}
	}
	pool := g.sampleFor(name)
	if len(pool) == 0 {
		return g.fallbackLiteral(name)
	}
	return g.asLiteral(name, pool[g.rng.Intn(len(pool))])
}

// asLiteral wraps a sampled text value as a SQL literal according to the
// column's canonical family. Numeric/bool families are emitted bare; strings,
// dates and times are single-quoted (with embedded quotes doubled). This is
// what turns a sampled "bob" into 'bob' instead of a bare identifier.
func (g *Generator) asLiteral(name, value string) string {
	family := ""
	lower := strings.ToLower(name)
	if i := strings.LastIndex(lower, "."); i >= 0 {
		lower = lower[i+1:]
	}
	if g.sampler != nil {
		family = g.sampler.TypeFamily[lower]
	}
	switch family {
	case "integer", "decimal", "float", "bool":
		return value
	default:
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
}

// substitutionValue returns a safe candidate for a ${...} expression. Raw
// substitution is most often used for column names or ORDER BY direction, so
// we pick a real column name from the sampled schema rather than a random
// string (which would be a syntax error or an injection-shaped payload).
func (g *Generator) substitutionValue(expr string) string {
	name := strings.ToLower(strings.TrimSpace(strings.SplitN(expr, ",", 2)[0]))
	if strings.Contains(name, "asc") || strings.Contains(name, "desc") {
		if g.rng.Intn(2) == 0 {
			return "ASC"
		}
		return "DESC"
	}
	if g.sampler != nil && len(g.sampler.ColumnNames) > 0 {
		return g.sampler.ColumnNames[g.rng.Intn(len(g.sampler.ColumnNames))]
	}
	return "1"
}

func (g *Generator) sampleFor(name string) []string {
	if g.sampler == nil {
		return nil
	}
	lower := strings.ToLower(name)
	// A property like "user.id" samples the "id" column.
	if i := strings.LastIndex(lower, "."); i >= 0 {
		lower = lower[i+1:]
	}
	return g.sampler.Columns[lower]
}

func (g *Generator) fallbackLiteral(name string) string {
	lower := strings.ToLower(name)
	family := ""
	if g.sampler != nil {
		family = g.sampler.TypeFamily[lower]
	}
	switch family {
	case "integer":
		return fmt.Sprintf("%d", g.rng.Intn(100))
	case "decimal", "float":
		return fmt.Sprintf("%d.%d", g.rng.Intn(100), g.rng.Intn(100))
	case "bool":
		if g.rng.Intn(2) == 0 {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprintf("'%d'", g.rng.Intn(1000))
	}
}
