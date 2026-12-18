package list

import "testing"

func TestListShortNamesAreUnique(t *testing.T) {
	seen := make(map[string]string)
	for _, object := range Objects() {
		short := ShortName(object)
		if short == "" {
			// views intentionally has no short name; it is reached by full name.
			continue
		}
		if len(short) < 3 || len(short) > 4 {
			t.Errorf("%s short name %q is not 3–4 letters", object, short)
		}
		for _, name := range Objects() {
			if short == name {
				t.Errorf("%s short name %q collides with object name %q", object, short, name)
			}
		}
		if prev, ok := seen[short]; ok {
			t.Errorf("short name %q used by both %s and %s", short, prev, object)
		}
		seen[short] = object
	}
	if _, ok := seen["vws"]; ok {
		t.Error("retired alias vws is still registered")
	}
}

func TestShortNamesFollowObjectOrder(t *testing.T) {
	objs := Objects()
	shorts := ShortNames()
	if len(shorts) != len(objs) {
		t.Fatalf("ShortNames = %d, want %d", len(shorts), len(objs))
	}
	for i, o := range objs {
		if shorts[i] != ShortName(o) {
			t.Errorf("ShortNames[%d] = %q, want %q (for %s)", i, shorts[i], ShortName(o), o)
		}
	}
}

func TestShortNameUnknownIsEmpty(t *testing.T) {
	if got := ShortName("nope"); got != "" {
		t.Errorf("unknown object short = %q, want empty (no alias)", got)
	}
	if got := ShortName(ObjectViews); got != "" {
		t.Errorf("views short = %q, want empty (no alias)", got)
	}
}

func TestFullNamesAreCanonicalObjectNames(t *testing.T) {
	full := FullNames()
	objs := Objects()
	if len(full) != len(objs) {
		t.Fatalf("FullNames = %d, want %d", len(full), len(objs))
	}
	for i, o := range objs {
		if full[i] != o {
			t.Errorf("FullNames[%d] = %q, want object name %q", i, full[i], o)
		}
		// The canonical full name and its short alias must never collide: both
		// spellings are accepted by Cobra and resolve to the same leaf.
		if full[i] == ShortName(o) {
			t.Errorf("object %q: canonical name collides with its alias", o)
		}
	}
}
