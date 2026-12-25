package list

// objectShort maps a list object (its long name, which the query builders key
// on and which is now the Cobra command's canonical Use) to the CLI short name
// kept as the registered alias. Aligned with `show` and `compare`, the full name
// is canonical and the short name stays a valid alias, so `imex list --help`
// lists the full names and both `imex list tables -D mydb` and `imex list tab
// -D mydb` resolve to the same leaf (same flags, same help, same exit codes).
//
// Short names are three or four letters. An object with no entry (views) has no
// short name and is reachable only by its full name. The set is fixed rather
// than prefix-generated: each name is checked to be unique, 3–4 letters when
// present, and disjoint from the object names by TestListShortNamesAreUnique.
var objectShort = map[string]string{
	ObjectDatabases:  "dbs",
	ObjectSchemas:    "sche",
	ObjectTables:     "tab",
	ObjectColumns:    "col",
	ObjectIndexes:    "idx",
	ObjectTriggers:   "trg",
	ObjectProcedures: "proc",
	ObjectFunctions:  "func",
	ObjectEvents:     "evt",
	ObjectOutlines:   "otl",
}

// ShortName returns the alias for one object, or "" when the object has no
// short name (views). The full object name is the canonical command name;
// callers that build the command tree pass a non-empty ShortName as the alias.
func ShortName(object string) string {
	return objectShort[object]
}

// ShortNames returns every object's short alias in Objects() order, including
// "" for objects without one, so it stays index-aligned with Objects().
func ShortNames() []string {
	objs := Objects()
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = ShortName(o)
	}
	return out
}

// FullNames returns the canonical full names in Objects() order, for the list
// parent command's help and usage messages now that full names are canonical
// there (the same role show.FullNames() plays for show).
func FullNames() []string {
	return Objects()
}
