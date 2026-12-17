package catalog

import (
	"sort"

	"github.com/imex/internal/compare"
)

// ChangeKind classifies how one object differs between two snapshots.
type ChangeKind string

const (
	ChangeSame         ChangeKind = "same"
	ChangeAdded        ChangeKind = "added"         // present only on the right (new after upgrade)
	ChangeRemoved      ChangeKind = "removed"       // present only on the left (gone after upgrade)
	ChangeDefChanged   ChangeKind = "def-changed"   // definition text differs (normalised)
	ChangeAttrsChanged ChangeKind = "attrs-changed" // captured attributes differ
)

// AttrDiff is one changed attribute.
type AttrDiff struct {
	Key   string
	Left  string
	Right string
}

// ObjectChange is the comparison result for one object key.
type ObjectChange struct {
	Key       string
	Kind      string
	Schema    string
	Name      string
	Change    ChangeKind
	AttrDiffs []AttrDiff
	DefDiff   *compare.DefinitionComparison // set when ChangeDefChanged
}

// Comparison is the full result of comparing two snapshots.
type Comparison struct {
	LeftSource  string
	RightSource string
	Changes     []ObjectChange // sorted by Key
	Counts      struct {
		Same, Added, Removed, DefChanged, AttrsChanged int
		// Diff is the number of non-same changes (the CI gate count).
		Diff int
	}
	Same bool // true when Diff == 0
}

// CompareSnapshots aligns two snapshots by Object.Key and classifies every
// object. Definitions are compared with the same line normaliser the compare
// definition subcommands use, so keyword case, whitespace and trailing
// semicolons do not create false drift. Attributes compare by key/value with
// the volatile fields already excluded at capture time; a hand-written snapshot
// may still carry them, so they are filtered here too.
func CompareSnapshots(left, right *Snapshot) *Comparison {
	rep := &Comparison{
		LeftSource:  left.Meta.Source,
		RightSource: right.Meta.Source,
		Same:        true,
	}
	lmap := indexObjects(left.Objects)
	rmap := indexObjects(right.Objects)

	keys := make([]string, 0, len(lmap)+len(rmap))
	for k := range lmap {
		keys = append(keys, k)
	}
	for k := range rmap {
		if _, ok := lmap[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	for _, key := range keys {
		lo, inL := lmap[key]
		ro, inR := rmap[key]
		base := ObjectChange{Key: key}
		switch {
		case inL && !inR:
			base.Kind, base.Schema, base.Name = lo.Kind, lo.Schema, lo.Name
			base.Change = ChangeRemoved
			rep.Counts.Removed++
			rep.Counts.Diff++
			rep.Same = false
		case !inL && inR:
			base.Kind, base.Schema, base.Name = ro.Kind, ro.Schema, ro.Name
			base.Change = ChangeAdded
			rep.Counts.Added++
			rep.Counts.Diff++
			rep.Same = false
		default:
			base.Kind, base.Schema, base.Name = lo.Kind, lo.Schema, lo.Name
			defChanged := definitionsDiffer(lo.Definition, ro.Definition)
			attrDiffs := compareAttrs(lo.Attrs, ro.Attrs)
			switch {
			case defChanged:
				base.Change = ChangeDefChanged
				leftDef := compare.DefinitionText{Schema: lo.Schema, Name: lo.Name, Lines: compare.NormaliseDefinitionLines(lo.Definition)}
				rightDef := compare.DefinitionText{Schema: ro.Schema, Name: ro.Name, Lines: compare.NormaliseDefinitionLines(ro.Definition)}
				d := compare.CompareDefinition(lo.Kind, leftDef, rightDef)
				base.DefDiff = &d
				rep.Counts.DefChanged++
				rep.Counts.Diff++
				rep.Same = false
			case len(attrDiffs) > 0:
				base.Change = ChangeAttrsChanged
				base.AttrDiffs = attrDiffs
				rep.Counts.AttrsChanged++
				rep.Counts.Diff++
				rep.Same = false
			default:
				base.Change = ChangeSame
				rep.Counts.Same++
			}
		}
		rep.Changes = append(rep.Changes, base)
	}
	return rep
}

func indexObjects(objs []Object) map[string]Object {
	m := make(map[string]Object, len(objs))
	for _, o := range objs {
		m[o.Key()] = o
	}
	return m
}

// definitionsDiffer compares normalised definition lines. A definition absent
// on both sides is equal; absent on one side and present on the other differs.
func definitionsDiffer(left, right string) bool {
	ll := compare.NormaliseDefinitionLines(left)
	rl := compare.NormaliseDefinitionLines(right)
	if len(ll) != len(rl) {
		return true
	}
	for i := range ll {
		if ll[i] != rl[i] {
			return true
		}
	}
	return false
}

func compareAttrs(left, right map[string]string) []AttrDiff {
	keys := map[string]bool{}
	for k := range left {
		if !volatileAttrs[k] {
			keys[k] = true
		}
	}
	for k := range right {
		if !volatileAttrs[k] {
			keys[k] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var diffs []AttrDiff
	for _, k := range sorted {
		lv, rv := left[k], right[k]
		if lv != rv {
			diffs = append(diffs, AttrDiff{Key: k, Left: lv, Right: rv})
		}
	}
	return diffs
}

// qualName renders "schema.name" (or just "name") for reports.
func (c ObjectChange) qualName() string {
	if c.Schema != "" {
		return c.Schema + "." + c.Name
	}
	return c.Name
}
