package compare

import (
	"sort"
	"strings"
)

// Compare builds a Report from two already-read tables. It never dials and
// never touches a catalogue, so the comparison rules can be unit-tested with
// hand-built Table values.
//
// Columns are paired by name (case-insensitively, since DM stores upper case
// and PG lower). Indexes are paired by name the same way; an index present on
// only one side is a separate field. Every paired attribute is classified into
// Same/Word/Diff; Same is true only when every field is Same.
func Compare(left, right Table) Report {
	rep := Report{Left: left, Right: right, Same: true}

	// Table-level attributes (charset, collation, comment) are compared
	// alongside columns and indexes. Render sorts fields by level then kind, so
	// these appear in the same table as everything else.
	rep.add(Field{Kind: "table", Ref: left.Name, Attr: "charset",
		Left: show(left.Charset), Right: show(right.Charset),
		Level: tableAttrLevel(left.Charset, right.Charset, left.Engine, right.Engine)})
	rep.add(Field{Kind: "table", Ref: left.Name, Attr: "collation",
		Left: show(left.Collation), Right: show(right.Collation),
		Level: tableAttrLevel(left.Collation, right.Collation, left.Engine, right.Engine)})
	rep.add(Field{Kind: "table", Ref: left.Name, Attr: "comment",
		Left: show(left.Comment), Right: show(right.Comment),
		Level: commentLevel(left.Comment, right.Comment)})

	// Column name -> column, lower-cased for pairing.
	lCols := map[string]Column{}
	rCols := map[string]Column{}
	lOrder := make([]string, 0, len(left.Cols))
	rOrder := make([]string, 0, len(right.Cols))
	for _, c := range left.Cols {
		k := strings.ToLower(c.Name)
		lCols[k] = c
		lOrder = append(lOrder, k)
	}
	for _, c := range right.Cols {
		k := strings.ToLower(c.Name)
		rCols[k] = c
		rOrder = append(rOrder, k)
	}

	// Columns present on both sides, walked in left's ordinal order.
	for _, k := range lOrder {
		lc := lCols[k]
		if rc, ok := rCols[k]; ok {
			compareColumns(&rep, lc, rc)
		} else {
			rep.add(Field{Kind: "missing column", Ref: lc.Name, Attr: "in right table", Left: "present", Right: "", Level: Diff})
		}
	}
	// Columns present only on the right, in right's ordinal order.
	for _, k := range rOrder {
		if _, ok := lCols[k]; !ok {
			rc := rCols[k]
			rep.add(Field{Kind: "missing column", Ref: rc.Name, Attr: "in left table", Left: "", Right: "present", Level: Diff})
		}
	}

	compareIndexes(&rep, left.Idx, right.Idx)
	return rep
}

func compareColumns(rep *Report, l, r Column) {
	fields := []Field{
		{Kind: "column", Ref: l.Name, Attr: "type", Left: l.Type, Right: r.Type, Level: typeLevel(l, r)},
		{Kind: "column", Ref: l.Name, Attr: "nullable", Left: l.Nullable, Right: r.Nullable, Level: nullableLevel(l.Nullable, r.Nullable)},
		{Kind: "column", Ref: l.Name, Attr: "default", Left: show(l.Default), Right: show(r.Default), Level: defaultLevel(l.Default, r.Default)},
		{Kind: "column", Ref: l.Name, Attr: "key", Left: show(l.Key), Right: show(r.Key), Level: keyLevel(l.Key, r.Key)},
		{Kind: "column", Ref: l.Name, Attr: "extra", Left: show(l.Extra), Right: show(r.Extra), Level: extraLevel(l.Extra, r.Extra)},
		{Kind: "column", Ref: l.Name, Attr: "comment", Left: show(l.Comment), Right: show(r.Comment), Level: wordOrDiff(l.Comment, r.Comment)},
		{Kind: "column", Ref: l.Name, Attr: "charset", Left: show(l.Charset), Right: show(r.Charset), Level: charsetLevel(l.Charset, r.Charset)},
		{Kind: "column", Ref: l.Name, Attr: "collation", Left: show(l.Collation), Right: show(r.Collation), Level: charsetLevel(l.Collation, r.Collation)},
	}
	for _, f := range fields {
		rep.add(f)
	}
}

// compareIndexes pairs indexes by their structural signature, not their name.
// Index names are engine-chosen (MySQL PRIMARY vs PG <table>_pkey vs DM's
// generated names) and would produce a wall of meaningless "missing index"
// rows across engines. The signature is (unique, ordered key columns): two
// indexes with the same signature are considered the same index, and their
// differing names are reported as a single Word field. Key order matters:
// (a,b) and (b,a) have different signatures.
//
// Signatures are a multiset, not a set: MySQL happily allows two indexes on
// the same column with different names (k1(a), k2(a)). Grouping by signature
// must therefore count occurrences, not keep one Index per signature — the
// old map[string]Index form silently dropped the extra index and emitted
// duplicated Word rows against the single index on the other side. Each
// signature group is paired in sorted name order; the surplus on either side
// becomes a real missing-index Diff.
func compareIndexes(rep *Report, l, r []Index) {
	lSig := map[string][]Index{}
	rSig := map[string][]Index{}
	for _, ix := range l {
		k := indexSignature(ix)
		lSig[k] = append(lSig[k], ix)
	}
	for _, ix := range r {
		k := indexSignature(ix)
		rSig[k] = append(rSig[k], ix)
	}
	keys := make([]string, 0, len(lSig)+len(rSig))
	seen := map[string]bool{}
	for _, ix := range l {
		k := indexSignature(ix)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, ix := range r {
		k := indexSignature(ix)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	for _, k := range keys {
		ls, rs := lSig[k], rSig[k]
		sort.Slice(ls, func(i, j int) bool { return strings.ToLower(ls[i].Name) < strings.ToLower(ls[j].Name) })
		sort.Slice(rs, func(i, j int) bool { return strings.ToLower(rs[i].Name) < strings.ToLower(rs[j].Name) })
		pairs := len(ls)
		if len(rs) < pairs {
			pairs = len(rs)
		}
		for i := 0; i < pairs; i++ {
			li, ri := ls[i], rs[i]
			// Same signature: the index is structurally identical. A different
			// engine-chosen name is a Word difference, not a real one.
			if nameLevel := wordOrDiff(strings.ToLower(li.Name), strings.ToLower(ri.Name)); nameLevel != Same {
				rep.add(Field{Kind: "index", Ref: li.Name, Attr: "name",
					Left: li.Name, Right: ri.Name, Level: Word})
			}
		}
		for _, li := range ls[pairs:] {
			rep.add(Field{Kind: "missing index", Ref: li.Name, Attr: "in right table", Left: indexDesc(li), Right: "", Level: Diff})
		}
		for _, ri := range rs[pairs:] {
			rep.add(Field{Kind: "missing index", Ref: ri.Name, Attr: "in left table", Left: "", Right: indexDesc(ri), Level: Diff})
		}
	}
}

// indexSignature is the name-independent identity of an index: whether it is
// unique plus its ordered key columns, lower-cased for cross-engine pairing.
func indexSignature(ix Index) string {
	return uniqueWord(ix.NonUnique) + "|" + strings.ToLower(keyCols(ix.Cols))
}

func (rep *Report) add(f Field) {
	if f.Level == Same {
		rep.Counts.Same++
		// Keep matching fields in their own slice: the default view renders
		// Fields (differences only), while --show-same merges SameFields in.
		// Readers that rely on Fields being diff-only are unaffected.
		rep.SameFields = append(rep.SameFields, f)
		return
	}
	rep.Same = false
	switch f.Level {
	case Word:
		rep.Counts.Word++
	case Diff:
		rep.Counts.Diff++
	}
	rep.Fields = append(rep.Fields, f)
}

func show(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func keyCols(cols []IndexCol) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		parts = append(parts, c.Column)
	}
	return strings.Join(parts, ", ")
}

func indexDesc(ix Index) string {
	u := "non-unique"
	if uniqueWord(ix.NonUnique) == "unique" {
		u = "unique"
	}
	return u + "(" + keyCols(ix.Cols) + ")"
}

func uniqueWord(s string) string {
	switch strings.TrimSpace(s) {
	case "0", "NO", "UNIQUE", "UNIQUENESS=UNIQUE", "true":
		return "unique"
	default:
		return "non-unique"
	}
}

// IgnoreSpec is the set of columns and attributes a compare run should skip.
// Column names are matched case-insensitively (catalogues disagree on case);
// attribute names are matched against Field.Attr across every object, so
// ignoring "comment" drops both table and column comments.
type IgnoreSpec struct {
	Columns []string
	Attrs   []string
}

// ValidAttrs is the closed vocabulary --ignore-attrs accepts. Rejecting
// unknown names at the CLI keeps a typo from silently widening the comparison.
// "name" is the engine-chosen index name; the rest are column/table attributes.
// Existence markers ("in right table"/"in left table") are deliberately absent:
// a missing object is dropped by --ignore-columns only.
var ValidAttrs = []string{
	"charset", "collation", "comment", "default", "extra", "key",
	"name", "nullable", "type",
}

// IsValidAttr reports whether s is a supported --ignore-attrs value.
func IsValidAttr(s string) bool {
	n := strings.ToLower(strings.TrimSpace(s))
	for _, a := range ValidAttrs {
		if n == a {
			return true
		}
	}
	return false
}

// WithIgnore returns a copy of rep with the ignored fields removed and the
// counts recomputed from what remains. It is deliberately pure: the unfiltered
// report stays intact for callers that want the full picture, and
// --fail-on-diff reads the recomputed Diff count, so a deliberately ignored
// drift cannot trip CI.
func (rep Report) WithIgnore(spec IgnoreSpec) Report {
	out := rep
	out.Fields = nil
	out.SameFields = nil
	out.Counts.Same, out.Counts.Word, out.Counts.Diff = 0, 0, 0
	out.Same = true

	cols, attrs := foldNames(spec.Columns), foldNames(spec.Attrs)
	add := func(f Field) {
		if ignoredField(f, cols, attrs) {
			return
		}
		switch f.Level {
		case Same:
			out.Counts.Same++
			out.SameFields = append(out.SameFields, f)
		case Word:
			out.Counts.Word++
			out.Same = false
			out.Fields = append(out.Fields, f)
		case Diff:
			out.Counts.Diff++
			out.Same = false
			out.Fields = append(out.Fields, f)
		}
	}
	for _, f := range rep.Fields {
		add(f)
	}
	for _, f := range rep.SameFields {
		add(f)
	}
	return out
}

func foldNames(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			m[n] = true
		}
	}
	return m
}

func ignoredField(f Field, cols, attrs map[string]bool) bool {
	if attrs[strings.ToLower(f.Attr)] {
		return true
	}
	if f.Kind == "column" || f.Kind == "missing column" {
		return cols[strings.ToLower(f.Ref)]
	}
	return false
}
