package cmd

import (
	"testing"
)

// TestCompareAliasResolve pins the `cmp` shorthand for `compare`: it is a
// Cobra alias on the command, so `imex cmp ...` resolves to the same leaf with
// the canonical name `compare`. Like export/imp, the alias is not printed in
// --help, so the oracle `## compare` body stays byte-identical.
func TestCompareAliasResolve(t *testing.T) {
	cmd := newCompareCmd()
	if cmd.Name() != "compare" {
		t.Fatalf("compare canonical name = %q, want %q", cmd.Name(), "compare")
	}
	found := false
	for _, a := range cmd.Aliases {
		if a == "cmp" {
			found = true
		}
	}
	if !found {
		t.Fatalf("compare aliases = %v, want to include %q", cmd.Aliases, "cmp")
	}

	// Resolving the shorthand must reach the canonical command, so the version
	// banner, log fields and exit codes all use `compare`, never `cmp`.
	leaf, _, err := rootCmd.Find([]string{"cmp"})
	if err != nil {
		t.Fatalf("Find(cmp): %v", err)
	}
	if leaf.Name() != "compare" {
		t.Fatalf("cmp resolved to %q, want canonical %q", leaf.Name(), "compare")
	}
}
