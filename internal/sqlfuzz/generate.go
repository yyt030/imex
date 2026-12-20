package sqlfuzz

import (
	"fmt"
	"math/rand"
	"sort"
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
	// decisions supplies structural choices. Default is randomDecisions (the
	// historical RNG-driven behaviour); exhaustive mode swaps in a precomputed
	// per-node assignment.
	decisions decisionSource
	// foreachItems is the max number of items a <foreach> emits.
	foreachItems int
	// foreachItem/foreachIndex track the active <foreach> loop so #{item}
	// binds a distinct sampled value per iteration.
	foreachItem  string
	foreachIndex int
}

func NewGenerator(rng *rand.Rand, sampler *Sampler) *Generator {
	return &Generator{rng: rng, sampler: sampler, decisions: randomDecisions{rng: rng}, foreachItems: 5}
}

// SetExhaustive makes the generator consume structural decisions from a
// precomputed per-node assignment instead of the RNG. Value sampling still
// uses the RNG, so a fixed seed stays reproducible.
func (g *Generator) SetExhaustive(values map[*Node]int) {
	g.decisions = exhaustiveDecisions{values: values}
}

// SetRandom restores the historical RNG-driven structural decisions.
func (g *Generator) SetRandom() {
	g.decisions = randomDecisions{rng: g.rng}
}

// Generate expands one statement into one concrete SQL string (SELECT or DML).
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
		b.WriteString(g.substitutionValueAt(n, n.Text))
	case "include":
		refid := strings.TrimSpace(n.Attrs["refid"])
		// A dynamic refid (e.g. <include refid="${sqlToInclude}">) cannot be
		// resolved statically: the id comes from a runtime MyBatis variable.
		// Treat it as a random switch and expand one of the real <sql> ids so
		// the statement still generates valid SQL instead of failing the whole
		// mapper. Candidates are sorted so a fixed seed stays reproducible.
		if isDynamicRefid(refid) {
			resolved, ok := g.resolveDynamicRefid(refs)
			if !ok {
				return fmt.Errorf("<include refid=%q> has no <sql> fragment to expand", refid)
			}
			refid = resolved
		}
		frag, ok := refs[refid]
		if !ok {
			return fmt.Errorf("<include refid=%q> not found", refid)
		}
		return g.render(b, frag, refs, depth+1)
	case "if":
		// Random mode: emit the body about half the time. Exhaustive mode:
		// follow the precomputed decision for this node.
		if g.decisions.ifTake(n) {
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
		idx := g.decisions.chooseBranch(n, len(whens), len(otherwise))
		if idx >= 0 && idx < len(whens) {
			picked = whens[idx].Children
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
	case "selectKey":
		// MyBatis <selectKey> (inside <insert>/<update>) emits a nested SELECT
		// to fetch a generated key. It is not part of the DML statement text
		// and would produce invalid SQL if rendered inline, so skip it
		// entirely — just as the JDBC driver does when running the main SQL.
		return nil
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
	count := g.decisions.foreachCount(n, g.foreachItems) // 1..foreachItems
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

// familyFor returns the refined family for a placeholder name, matching on the
// trailing identifier so "user.id" samples the "id" column's family. A nil
// sampler (fully offline generation) yields "" and every literal falls back to
// the string form.
func (g *Generator) familyFor(name string) string {
	if g.sampler == nil {
		return ""
	}
	lower := strings.ToLower(name)
	if i := strings.LastIndex(lower, "."); i >= 0 {
		lower = lower[i+1:]
	}
	return g.sampler.TypeFamily[lower]
}

// asLiteral wraps a sampled text value as a SQL literal according to the
// column's refined family. Numbers and booleans are emitted bare; strings,
// dates, times, timestamps and binary values are single-quoted (with embedded
// quotes doubled). This is what turns a sampled "bob" into 'bob' instead of a
// bare identifier. The numeric/date split is why DECIMAL and DATETIME must not
// be folded into one family by the coarse backend classifier.
func (g *Generator) asLiteral(name, value string) string {
	switch g.familyFor(name) {
	case "integer", "decimal", "float", "bool", "year":
		return value
	default: // string, binary, date, time, timestamp, unknown
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
}

// isDynamicRefid reports whether an <include refid="..."> value is a
// substitution/placeholder expression rather than a literal <sql> id. MyBatis
// allows the refid itself to come from a variable, e.g. "${sqlToInclude}".
func isDynamicRefid(refid string) bool {
	return strings.Contains(refid, "${") || strings.Contains(refid, "#{")
}

// resolveDynamicRefid picks one of the mapper's real <sql> fragment ids to
// stand in for a dynamic refid. It excludes the empty id and sorts candidates
// so the choice is deterministic for a fixed seed. Returns ok=false when the
// mapper defines no usable fragment (nothing can be expanded).
func (g *Generator) resolveDynamicRefid(refs map[string]*Node) (string, bool) {
	candidates := make([]string, 0, len(refs))
	for id := range refs {
		if strings.TrimSpace(id) != "" {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	sort.Strings(candidates)
	return candidates[g.rng.Intn(len(candidates))], true
}

// substitutionValue is the node-less entry point used by direct unit tests.
// Runtime rendering uses substitutionValueAt so ORDER BY direction decisions
// can be bound to the node in exhaustive mode.
func (g *Generator) substitutionValue(expr string) string {
	return g.substitutionValueAt(nil, expr)
}

// substitutionValueAt returns a safe candidate for a ${...} expression. Raw
// substitution is most often used for column names or ORDER BY direction, so
// we pick a real column name or an ASC/DESC keyword from the sampled schema
// rather than a random string (which would be a syntax error or an
// injection-shaped payload).
//
// Distinguishing direction from column is important: emitting a column name
// where a direction is expected produces "ORDER BY id name", a syntax error,
// and emitting ASC/DESC where a column is expected is equally wrong. Names
// with column semantics (orderBy, orderCol, col, column, field) win over
// direction semantics; the rest are matched against a direction vocabulary
// (dir, direction, sort, order, sortDir, ...) plus the historical asc/desc
// suffix兼容. Anything unrecognised falls back to a column name, the safe
// default that keeps the generated SQL parseable.
func (g *Generator) substitutionValueAt(n *Node, expr string) string {
	name := normalizeSubstName(expr)
	// Column semantics take precedence: ${orderBy} in "ORDER BY ${orderBy}"
	// is a column, not a direction. Never turn these into ASC/DESC.
	for _, col := range []string{"col", "column", "field", "by"} {
		if strings.Contains(name, col) {
			return g.randomColumnName()
		}
	}
	if isDirectionName(name) {
		if g.decisions.directionAsc(n) {
			return "ASC"
		}
		return "DESC"
	}
	return g.randomColumnName()
}

// normalizeSubstName lowercases a ${...} expression, drops any jdbcType-style
// suffix after a comma and any qualifier before a dot, then strips characters
// that cannot appear in a Go/Java identifier. So "user.sortDir,jdbcType=VARCHAR"
// becomes "sortdir".
func normalizeSubstName(expr string) string {
	name := strings.TrimSpace(strings.SplitN(expr, ",", 2)[0])
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isDirectionName reports whether a normalised substitution name carries
// ORDER BY direction semantics.
func isDirectionName(name string) bool {
	// Exact vocabulary covers the common MyBatis parameter names.
	for _, tok := range []string{
		"asc", "desc", "ascending", "descending",
		"dir", "direction", "sort", "order",
		"sortdir", "orderdir", "sortorder", "orderdirection", "sortdirection",
		"sorttype", "ordertype",
	} {
		if name == tok {
			return true
		}
	}
	// Historical compatibility: names ending in asc/desc (e.g. "sortAsc")
	// were treated as directions before the vocabulary was introduced.
	return strings.HasSuffix(name, "asc") || strings.HasSuffix(name, "desc")
}

// randomColumnName returns a real sampled column name, or "1" (a harmless
// ordinal) when no schema is available.
func (g *Generator) randomColumnName() string {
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

// fallbackLiteral builds a type-correct literal when a column has no sampled
// value (empty table, all-NULL column, or a placeholder whose name is absent
// from the sampler). Each refined family produces a literal that parses on all
// supported engines:
//
//	integer/year  bare whole number
//	decimal/float bare number with a fractional part
//	bool          0 / 1 (portable across engines that lack TRUE/FALSE literals)
//	date          'YYYY-MM-DD'
//	time          'HH:MM:SS'
//	timestamp     'YYYY-MM-DD HH:MM:SS'
//	binary/string single-quoted text
//
// Values are drawn from g.rng so a fixed seed stays byte-for-byte reproducible.
func (g *Generator) fallbackLiteral(name string) string {
	family := g.familyFor(name)
	switch family {
	case "integer":
		return fmt.Sprintf("%d", g.rng.Intn(100))
	case "year":
		return fmt.Sprintf("%d", 2000+g.rng.Intn(25))
	case "decimal", "float":
		return fmt.Sprintf("%d.%02d", g.rng.Intn(100), g.rng.Intn(100))
	case "bool":
		if g.rng.Intn(2) == 0 {
			return "1"
		}
		return "0"
	case "date":
		return fmt.Sprintf("'%04d-%02d-%02d'", 2020+g.rng.Intn(6), 1+g.rng.Intn(12), 1+g.rng.Intn(28))
	case "time":
		return fmt.Sprintf("'%02d:%02d:%02d'", g.rng.Intn(24), g.rng.Intn(60), g.rng.Intn(60))
	case "timestamp":
		return fmt.Sprintf("'%04d-%02d-%02d %02d:%02d:%02d'",
			2020+g.rng.Intn(6), 1+g.rng.Intn(12), 1+g.rng.Intn(28),
			g.rng.Intn(24), g.rng.Intn(60), g.rng.Intn(60))
	case "binary":
		// A plain quoted token is accepted as a byte/string predicate on every
		// engine; sampling still supplies real hex where the column has data.
		return fmt.Sprintf("'%d'", g.rng.Intn(1000))
	default: // string and unknown
		return fmt.Sprintf("'%d'", g.rng.Intn(1000))
	}
}
