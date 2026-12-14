// Package compare reads two tables' structure from the system catalogue and
// reports how they differ. It is the engine-side counterpart of the compare
// command: this package knows the catalogue queries and the comparison rules,
// while cmd owns flags, connections and output.
//
// The comparison is deliberately faithful rather than forgiving. Each engine
// reports its own type words and attributes; this package reads the same
// catalogue columns `list columns` and `list indexes` use, normalises what can
// be normalised, and classifies every difference into one of three levels so
// an operator can tell a cross-engine spelling difference from a real one.
package compare

// Level is how far apart two compared values are.
//
// Same means byte-equal after this package's normalisation. Word means the two
// values are the same concept spelled differently by two engines (MySQL INT(11)
// against PG integer, or YES against 1 for nullable): the run still reports a
// difference, but one an operator can expect across engines. Diff means a real
// structural difference such as a different length, a missing column or a
// different index.
//
// The strict-equality contract (the default the compare command ships with)
// treats Word as a difference too; the level only shapes the report, never the
// pass/fail decision. A future looser mode can promote Word to Same without
// touching the readers.
type Level int

const (
	Same Level = iota
	Word
	Diff
)

func (l Level) String() string {
	switch l {
	case Same:
		return "same"
	case Word:
		return "word"
	default:
		return "diff"
	}
}

// Column is one column read from an engine's catalogue, in the vocabulary the
// catalogue uses. Type is the raw type word (MySQL COLUMN_TYPE includes its
// display width, e.g. "int(11)"); the other fields are whatever the engine
// reports, left empty where it reports nothing.
type Column struct {
	Name      string
	Ordinal   int
	Type      string // raw type word, e.g. "int(11)", "character varying", "NUMBER"
	Nullable  string // "YES"/"NO"/"Y"/"N"/"0"/"1" depending on the engine
	Default   string // raw default text
	Key       string // "PRI"/"UNI"/"MUL"/"" (DM/MSSQL report nothing)
	Extra     string // "auto_increment"/"VIRTUAL GENERATED"/"" ...
	Comment   string
	Charset   string // character set name; empty where the engine reports none
	Collation string // collation name; empty where the engine reports none
}

// IndexCol is one position of an index key.
type IndexCol struct {
	Seq    int
	Column string
}

// Index is one index with its key columns in order. NonUnique is 0 for a
// unique index and 1 otherwise, matching the catalogue columns directly.
type Index struct {
	Name      string
	NonUnique string
	Cols      []IndexCol
}

// Table is one table's structure: its columns in ordinal order and its indexes
// in catalogue order. Primary and unique keys are derived from Index plus the
// column Key flags; they are not a separate query.
//
// Charset/Collation/Comment are the table-level attributes read from the
// catalogue. They are compared alongside columns and indexes. Each engine
// reports a different subset: MySQL carries all three, PG/Gauss report the
// database encoding as Charset but no table-level collation, DM/MSSQL may
// report only a comment. An attribute an engine does not report is left empty
// so the comparison can grade it as a vocabulary gap (Word) rather than a real
// structural difference.
type Table struct {
	Engine    string
	Schema    string
	Name      string
	Charset   string // table-level character set; empty when the engine reports none
	Collation string // table-level collation; empty when the engine reports none
	Comment   string // table comment; empty when the engine reports none or none is set
	Cols      []Column
	Idx       []Index
}

// Field is one reported difference. Ref names the object (a column, or an
// index's name); Attr names the compared attribute; Left and Right are the
// two values, and Level is how far apart they are.
type Field struct {
	Kind  string // "column", "missing column", "index", "missing index"
	Ref   string
	Attr  string
	Left  string
	Right string
	Level Level
}

// Report is the outcome of one comparison. Same is true only when no field is
// Word or Diff. Summary counts each level for the report footer.
//
// Fields holds only the differences (Word/Diff) and is what the default view
// renders. SameFields holds the matching fields separately, so --show-same can
// add them to the view without changing Fields' meaning or the readers that
// rely on it. Every compared attribute lands in exactly one of the two slices.
type Report struct {
	Left       Table
	Right      Table
	Fields     []Field
	SameFields []Field
	Same       bool
	Counts     struct {
		Same int
		Word int
		Diff int
	}

	// Data is set only when --data requested a full-table digest comparison.
	// nil keeps the structural-only report byte-identical to before. Same stays
	// the structural verdict; a data difference is carried by Data.Same and is
	// honoured by --fail-on-diff. Render shows both verdicts on separate lines.
	Data *DataComparison
}
