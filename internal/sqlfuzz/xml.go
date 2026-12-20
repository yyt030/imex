package sqlfuzz

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// Mapper is a parsed MyBatis mapper file: its namespace, the reusable <sql>
// fragments, and the ordered list of statements. Statements holds every
// supported statement (SELECT and DML) in document order; Selects is kept as a
// backward-compatible subset containing only SELECT statements.
type Mapper struct {
	Namespace  string
	Refs       map[string]*Node
	Selects    []*Statement // backward-compatible subset: SELECT only
	Statements []*Statement // all supported statements (SELECT + INSERT/UPDATE/DELETE)
}

// ParseMapper parses the XML into a Mapper. It uses a token stream rather than
// unmarshalling into a struct because a statement body is mixed content: literal
// SQL text and dynamic tags interleave, and their order is exactly what the
// generator must preserve. <sql>, <select>, <insert>, <update> and <delete>
// bodies are kept; resultMap, cache and other tags are ignored.
func ParseMapper(data []byte) (*Mapper, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	// MyBatis mappers are XML 1.0 but occasionally carry a DOCTYPE with an
	// external DTD (which we must not fetch) or a bare '&' inside SQL text.
	// Strict=false tolerates the latter; entities that matter (#{}, ${}, &gt;)
	// are handled at the token level.
	dec.Strict = false
	p := &parser{dec: dec}
	m := &Mapper{Refs: map[string]*Node{}}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xml parse: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "mapper":
			m.Namespace = attr(se, "namespace")
			children, err := p.parseChildren(se.Name.Local)
			if err != nil {
				return nil, err
			}
			for _, child := range children {
				switch child.Kind {
				case "sql":
					if id := child.Attrs["id"]; id != "" {
						// The <sql> node's children are its body.
						frag := &Node{Kind: "fragment", Children: child.Children}
						m.Refs[id] = frag
					}
				case "select", "insert", "update", "delete":
					kind := StatementKind(child.Kind)
					st := &Statement{
						ID:   child.Attrs["id"],
						Kind: kind,
						Root: &Node{Kind: "fragment", Children: child.Children},
						Refs: m.Refs,
					}
					m.Statements = append(m.Statements, st)
					if kind == StmtSelect {
						m.Selects = append(m.Selects, st)
					}
				}
			}
			// A mapper file has a single root; stop after it.
			return m, nil
		}
	}
	if len(m.Statements) == 0 {
		return nil, fmt.Errorf("no <select>/<insert>/<update>/<delete> statements found in mapper")
	}
	return m, nil
}

type parser struct {
	dec *xml.Decoder
}

// parseChildren parses elements until the matching end element named endTag.
// Text between children is buffered and flushed in order, with #{...} and
// ${...} split into placeholder/substitution nodes.
func (p *parser) parseChildren(endTag string) ([]*Node, error) {
	var nodes []*Node
	var text bytes.Buffer
	flush := func() {
		if text.Len() == 0 {
			return
		}
		nodes = append(nodes, splitText(text.String())...)
		text.Reset()
	}
	for {
		tok, err := p.dec.Token()
		if err == io.EOF {
			return nil, fmt.Errorf("unexpected EOF inside <%s>", endTag)
		}
		if err != nil {
			return nil, fmt.Errorf("xml parse: %w", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.StartElement:
			flush()
			child, err := p.parseElement(t)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, child)
		case xml.EndElement:
			if t.Name.Local == endTag {
				flush()
				return nodes, nil
			}
			return nil, fmt.Errorf("mismatched end </%s> inside <%s>", t.Name.Local, endTag)
		}
	}
}

// parseElement parses one dynamic tag and all of its descendants.
func (p *parser) parseElement(se xml.StartElement) (*Node, error) {
	kind := se.Name.Local
	n := &Node{Kind: kind, Attrs: attrs(se)}
	children, err := p.parseChildren(kind)
	if err != nil {
		return nil, err
	}
	n.Children = children
	return n, nil
}

// splitText turns a literal SQL text chunk into text/placeholder/substitution
// nodes, preserving order. #{...} is a bound parameter; ${...} is a raw string
// substitution (used for column names, ORDER BY direction, etc.).
func splitText(s string) []*Node {
	var nodes []*Node
	var text bytes.Buffer
	flushText := func() {
		if text.Len() > 0 {
			nodes = append(nodes, &Node{Kind: "text", Text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		if s[i] != '#' && s[i] != '$' || i+1 >= len(s) || s[i+1] != '{' {
			text.WriteByte(s[i])
			i++
			continue
		}
		// Find the closing brace. MyBatis property expressions do not contain
		// nested braces, so the first '}' terminates it.
		j := strings.IndexByte(s[i+2:], '}')
		if j < 0 {
			text.WriteByte(s[i])
			i++
			continue
		}
		flushText()
		end := i + 2 + j
		expr := strings.TrimSpace(s[i+2 : end])
		if s[i] == '#' {
			nodes = append(nodes, &Node{Kind: "placeholder", Text: expr})
		} else {
			nodes = append(nodes, &Node{Kind: "substitution", Text: expr})
		}
		i = end + 1
	}
	flushText()
	return nodes
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func attrs(se xml.StartElement) map[string]string {
	m := map[string]string{}
	for _, a := range se.Attr {
		m[a.Name.Local] = a.Value
	}
	return m
}
