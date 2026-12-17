package catalog

import (
	"fmt"
	"io"
	"strings"
)

// Render writes the catalog comparison as a human-readable report. It mirrors
// the shape of the other compare reports: a summary, then one block per changed
// object. With showSame, unchanged objects are listed too.
func Render(w io.Writer, rep *Comparison, showSame bool) error {
	var b strings.Builder
	b.WriteString("Catalog comparison\n")
	fmt.Fprintf(&b, "  left  : %s\n", blankIfEmpty(rep.LeftSource, "(unlabeled)"))
	fmt.Fprintf(&b, "  right : %s\n", blankIfEmpty(rep.RightSource, "(unlabeled)"))
	b.WriteString("\n")
	fmt.Fprintf(&b, "  added: %d   removed: %d   definition changed: %d   attributes changed: %d   same: %d\n",
		rep.Counts.Added, rep.Counts.Removed, rep.Counts.DefChanged, rep.Counts.AttrsChanged, rep.Counts.Same)
	if rep.Same {
		b.WriteString("\n  Catalogs match.\n")
	} else {
		fmt.Fprintf(&b, "\n  Catalogs differ: %d changed object(s).\n", rep.Counts.Diff)
	}

	for _, c := range rep.Changes {
		if c.Change == ChangeSame && !showSame {
			continue
		}
		b.WriteString("\n")
		switch c.Change {
		case ChangeAdded:
			fmt.Fprintf(&b, "[ADDED]   %s %s\n", c.Kind, c.qualName())
		case ChangeRemoved:
			fmt.Fprintf(&b, "[REMOVED] %s %s\n", c.Kind, c.qualName())
		case ChangeAttrsChanged:
			fmt.Fprintf(&b, "[ATTRS]   %s %s\n", c.Kind, c.qualName())
			for _, d := range c.AttrDiffs {
				fmt.Fprintf(&b, "    %-20s left=%q right=%q\n", d.Key, d.Left, d.Right)
			}
		case ChangeDefChanged:
			fmt.Fprintf(&b, "[DEF]     %s %s\n", c.Kind, c.qualName())
			if c.DefDiff != nil {
				// Show each differing line on its own two-line block so the full
				// text is readable on a narrow screen; a single wide table column
				// hides the very drift an upgrade operator needs to see.
				for _, line := range c.DefDiff.Lines {
					if line.Left == "" {
						fmt.Fprintf(&b, "      - (absent)\n")
					} else {
						fmt.Fprintf(&b, "      - %s\n", line.Left)
					}
					if line.Right == "" {
						fmt.Fprintf(&b, "      + (absent)\n")
					} else {
						fmt.Fprintf(&b, "      + %s\n", line.Right)
					}
				}
			}
		case ChangeSame:
			fmt.Fprintf(&b, "[SAME]    %s %s\n", c.Kind, c.qualName())
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func blankIfEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
