package sqlfuzz

import (
	"fmt"
	"math/rand"
	"strings"
)

// decisionSource supplies the structural choices of a mapper's dynamic tags.
// Two implementations exist:
//
//   - randomDecisions forwards every pick to the seeded RNG. It preserves the
//     historical RNG consumption order exactly, so `gen-mode random` output is
//     byte-for-byte identical to the pre-exhaustive implementation.
//   - exhaustiveDecisions reads a precomputed per-node assignment, letting the
//     generator enumerate every branch combination deterministically.
//
// Values sampled for #{} binds and ${} column names are NOT decisions: they
// continue to draw from the RNG in both modes, so a fixed seed stays
// reproducible and the value pool never multiplies the shape space.
type decisionSource interface {
	ifTake(n *Node) bool                            // <if>: emit body?
	chooseBranch(n *Node, whens, otherwise int) int // -1 = otherwise; else when index
	foreachCount(n *Node, max int) int              // 1..max items
	refidIndex(n *Node, candidates int) int         // 0..candidates-1
	directionAsc(n *Node) bool                      // ORDER BY ASC/DESC
}

// randomDecisions is the historical behaviour: each pick consumes RNG in the
// same order and with the same arity as the original inline code.
type randomDecisions struct{ rng *rand.Rand }

func (r randomDecisions) ifTake(n *Node) bool { return r.rng.Intn(2) == 0 }

func (r randomDecisions) chooseBranch(n *Node, whens, otherwise int) int {
	// Reproduce the original two-step logic: Intn(2) is always consumed when
	// whens>0 (it is the left operand of ||), then Intn(whens) only when a
	// when branch is actually chosen.
	if whens > 0 && (r.rng.Intn(2) == 0 || otherwise == 0) {
		return r.rng.Intn(whens)
	}
	return -1
}

func (r randomDecisions) foreachCount(n *Node, max int) int { return r.rng.Intn(max) + 1 }

func (r randomDecisions) refidIndex(n *Node, candidates int) int { return r.rng.Intn(candidates) }

func (r randomDecisions) directionAsc(n *Node) bool { return r.rng.Intn(2) == 0 }

// exhaustiveDecisions reads a value chosen per decision node. Node identity is
// the key: a decision node nested inside a <foreach> is bound once, so every
// iteration renders the same shape (it does not multiply the decision vector).
type exhaustiveDecisions struct{ values map[*Node]int }

func (e exhaustiveDecisions) ifTake(n *Node) bool { return e.values[n] == 0 }

func (e exhaustiveDecisions) chooseBranch(n *Node, whens, otherwise int) int {
	v := e.values[n]
	if v < whens {
		return v
	}
	return -1
}

func (e exhaustiveDecisions) foreachCount(n *Node, max int) int { return e.values[n] + 1 }

func (e exhaustiveDecisions) refidIndex(n *Node, candidates int) int { return e.values[n] }

func (e exhaustiveDecisions) directionAsc(n *Node) bool { return e.values[n] == 0 }

// decisionPoint is one structural switch discovered while scanning a statement.
type decisionPoint struct {
	node   *Node
	domain int // number of alternatives for this switch
}

// exhaustivePlan is the complete decision space of one <select>: the ordered
// switch list plus the total number of combinations (product of domains).
type exhaustivePlan struct {
	points []decisionPoint
	total  int64
}

// buildExhaustivePlan scans st (including <sql> fragments pulled in by static
// <include>) and collects every structural switch. A dynamic refid is rejected:
// its candidate fragments carry different decision points and cannot be
// expressed as one stable per-node vector.
func buildExhaustivePlan(st *Statement, foreachItems int) (*exhaustivePlan, error) {
	if foreachItems < 1 {
		foreachItems = 1
	}
	if foreachItems > 10 {
		foreachItems = 10
	}
	p := &exhaustivePlan{}
	seen := map[*Node]bool{} // a shared <sql> fragment is scanned once
	var walk func(n *Node, depth int) error
	walk = func(n *Node, depth int) error {
		if n == nil {
			return nil
		}
		if depth > 32 {
			return fmt.Errorf("mapper nesting too deep while scanning")
		}
		if seen[n] {
			return nil
		}
		seen[n] = true
		switch n.Kind {
		case "if":
			p.points = append(p.points, decisionPoint{n, 2})
		case "choose":
			whens, otherwise := 0, 0
			for _, c := range n.Children {
				switch c.Kind {
				case "when":
					whens++
				case "otherwise":
					otherwise++
				}
			}
			d := whens
			if otherwise > 0 {
				d++
			}
			if d > 0 {
				p.points = append(p.points, decisionPoint{n, d})
			}
		case "foreach":
			p.points = append(p.points, decisionPoint{n, foreachItems})
		case "include":
			refid := strings.TrimSpace(n.Attrs["refid"])
			if isDynamicRefid(refid) {
				return fmt.Errorf("exhaustive mode does not support dynamic <include refid=%q>; use gen-mode random", refid)
			}
			frag, ok := st.Refs[refid]
			if !ok {
				return fmt.Errorf("<include refid=%q> not found", refid)
			}
			if err := walk(frag, depth+1); err != nil {
				return err
			}
		case "substitution":
			if isDirectionName(normalizeSubstName(n.Text)) {
				p.points = append(p.points, decisionPoint{n, 2})
			}
		}
		for _, c := range n.Children {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(st.Root, 0); err != nil {
		return nil, err
	}
	p.total = 1
	for _, pt := range p.points {
		if pt.domain < 1 {
			continue
		}
		if pt.domain > 0 && p.total > (1<<62)/int64(pt.domain) {
			return nil, fmt.Errorf("exhaustive combination count overflow")
		}
		p.total *= int64(pt.domain)
	}
	return p, nil
}

// combinationAt returns the i-th decision assignment in mixed-radix order
// (the last switch varies fastest). Each i maps to a unique per-node vector.
func (e *exhaustivePlan) combinationAt(i int64) map[*Node]int {
	values := make(map[*Node]int, len(e.points))
	rem := i
	for j := len(e.points) - 1; j >= 0; j-- {
		d := e.points[j].domain
		if d < 1 {
			d = 1
		}
		values[e.points[j].node] = int(rem % int64(d))
		rem /= int64(d)
	}
	return values
}
