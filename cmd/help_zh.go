package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// zhLocaleEnabled reports whether the effective UI locale asks for Simplified
// Chinese. Only the zh_CN locale qualifies (with an optional .encoding suffix,
// e.g. zh_CN.UTF-8 / zh_CN.GBK). Variants such as zh_TW, zh_HK or bare zh are
// deliberately NOT matched — the user scoped Chinese to zh_CN exactly.
//
// Precedence follows the POSIX convention: LC_ALL overrides LANG. When LC_ALL
// is unset or the neutral C/POSIX value, LANG is consulted. This gate is the
// ONLY gate for text translation: when false, no English text is replaced.
// Both locales still install a help template that shows command aliases; the
// non-zh_CN branch uses the English template (English text, aliases shown).
func zhLocaleEnabled() bool {
	loc, set := os.LookupEnv("LC_ALL")
	loc = strings.TrimSpace(loc)
	if !set || loc == "" {
		// LC_ALL unset (or empty): fall back to LANG.
		loc = strings.TrimSpace(os.Getenv("LANG"))
	}
	// An explicitly set LC_ALL=C/POSIX is authoritative and must NOT fall back
	// to LANG — that is the whole point of LC_ALL overriding LANG.
	if loc == "" || strings.EqualFold(loc, "C") || strings.EqualFold(loc, "POSIX") {
		return false
	}
	// Drop an optional .encoding or @modifier suffix.
	if i := strings.IndexAny(loc, ".@"); i >= 0 {
		loc = loc[:i]
	}
	return strings.EqualFold(strings.TrimSpace(loc), "zh_CN")
}

// helpRestore captures the original English text so a localized tree can be
// put back — used by tests that exercise both locale paths in one process.
type helpRestore struct {
	cmdShorts   map[*cobra.Command]string
	cmdLongs    map[*cobra.Command]string
	cmdExamples map[*cobra.Command]string
	flagUsage   map[*pflag.Flag]string
	helpTmpl    string
	usageTmpl   string
}

// localizeHelp prepares the help surface for both locales. In every locale it
// installs a usage template whose Available Commands list shows each command's
// aliases (English template for non-zh_CN, Chinese template for zh_CN). Text
// translation only happens for zh_CN. It returns a restore closure so a second
// Execute in the same process (tests) starts clean.
func localizeHelp(root *cobra.Command) func() {
	zh := zhLocaleEnabled()
	r := &helpRestore{
		cmdShorts:   map[*cobra.Command]string{},
		cmdLongs:    map[*cobra.Command]string{},
		cmdExamples: map[*cobra.Command]string{},
		flagUsage:   map[*pflag.Flag]string{},
		helpTmpl:    root.HelpTemplate(),
		usageTmpl:   root.UsageTemplate(),
	}
	// Materialise Cobra's generated help command and per-command help flags
	// before the walk, so their English text ("Help about any command" /
	// "help for <name>") is present and can be translated too. Cobra would add
	// these during Execute anyway; doing it early keeps the localized surface
	// complete.
	root.InitDefaultHelpCmd()
	var walk func(*cobra.Command)
	seenFlags := map[*pflag.Flag]bool{}
	walk = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		if v := c.Short; v != "" {
			r.cmdShorts[c] = v
			if zh {
				if translated, ok := zhText[v]; ok {
					c.Short = translated
				}
			}
		}
		if v := c.Long; v != "" {
			r.cmdLongs[c] = v
			if zh {
				if translated, ok := zhText[v]; ok {
					c.Long = translated
				}
			}
		}
		if v := c.Example; v != "" {
			r.cmdExamples[c] = v
			if zh {
				if translated, ok := zhText[v]; ok {
					c.Example = translated
				}
			}
		}
		localizeFlagSet(c.Flags(), r, seenFlags, zh)
		localizeFlagSet(c.PersistentFlags(), r, seenFlags, zh)
		localizeFlagSet(c.LocalFlags(), r, seenFlags, zh)
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	if zh {
		root.SetHelpTemplate(zhHelpTemplate)
		root.SetUsageTemplate(zhUsageTemplate)
	} else {
		root.SetUsageTemplate(enUsageTemplate)
	}
	return func() {
		for c, v := range r.cmdShorts {
			c.Short = v
		}
		for c, v := range r.cmdLongs {
			c.Long = v
		}
		for c, v := range r.cmdExamples {
			c.Example = v
		}
		for f, v := range r.flagUsage {
			f.Usage = v
		}
		root.SetHelpTemplate(r.helpTmpl)
		root.SetUsageTemplate(r.usageTmpl)
	}
}

func localizeFlagSet(fs *pflag.FlagSet, r *helpRestore, seen map[*pflag.Flag]bool, zh bool) {
	if fs == nil {
		return
	}
	fs.VisitAll(func(f *pflag.Flag) {
		if seen[f] {
			return
		}
		seen[f] = true
		v := f.Usage
		r.flagUsage[f] = v
		if !zh {
			return
		}
		if translated, ok := zhText[v]; ok {
			f.Usage = translated
			return
		}
		// Help flags are generated per command ("help for <path>"); translate
		// them by rule so no freshly generated command is left in English.
		if strings.HasPrefix(v, "help for ") {
			name := strings.TrimPrefix(v, "help for ")
			f.Usage = name + " 命令的帮助"
		}
	})
}

// zhName renders a command's CLI-visible name as the canonical name plus every
// alias, comma separated (e.g. "compare, cmp"). Both the English and Chinese
// Available Commands lists use it so aliases are visible in either language.
func zhName(c *cobra.Command) string {
	if c == nil || len(c.Aliases) == 0 {
		if c == nil {
			return ""
		}
		return c.Name()
	}
	return c.Name() + ", " + strings.Join(c.Aliases, ", ")
}

// cmdLabel renders a command name (with aliases) right-padded to the widest
// zhName among its siblings, so the Short column stays aligned even when alias
// suffixes make some names longer. Cobra's built-in .NamePadding is computed
// from bare command names only and would misalign those rows. A floor of 11
// mirrors Cobra's minNamePadding.
const minCmdLabelWidth = 11

func cmdLabel(c *cobra.Command) string {
	name := zhName(c)
	pad := minCmdLabelWidth
	if c != nil {
		if p := c.Parent(); p != nil {
			for _, s := range p.Commands() {
				if !s.IsAvailableCommand() && s.Name() != "help" {
					continue
				}
				if n := len(zhName(s)); n > pad {
					pad = n
				}
			}
		}
	}
	return fmt.Sprintf("%-*s", pad, name)
}

func init() {
	// Registered once at package init; both templates reference these helpers.
	cobra.AddTemplateFunc("zhName", zhName)
	cobra.AddTemplateFunc("cmdLabel", cmdLabel)
}

// enUsageTemplate mirrors Cobra's defaultUsageTemplate but renders each command
// name with its aliases via cmdLabel. Text stays English; only the Available
// Commands / Additional Commands lines differ from the upstream default.
const enUsageTemplate = `Usage:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

Aliases:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

Examples:
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Groups) 0}}

Available Commands:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{else}}{{range $group := .Groups}}

{{.Title}}{{range $cmds}}{{if (and (eq .GroupID $group.ID) (or .IsAvailableCommand (eq .Name "help")))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{end}}{{if not .AllChildCommandsHaveGroup}}

Additional Commands:{{range $cmds}}{{if (and (eq .GroupID "") (or .IsAvailableCommand (eq .Name "help")))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

Flags:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

Global Flags:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

Additional help topics:{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad .CommandPath .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} [command] --help" for more information about a command.{{end}}
`

// zhUsageTemplate mirrors Cobra's defaultUsageTemplate but localises the
// section labels and renders each command name with its aliases via zhName.
const zhUsageTemplate = `用法:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

别名:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

示例:
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Groups) 0}}

可用命令:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{else}}{{range $group := .Groups}}

{{.Title}}{{range $cmds}}{{if (and (eq .GroupID $group.ID) (or .IsAvailableCommand (eq .Name "help")))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{end}}{{if not .AllChildCommandsHaveGroup}}

附加命令:{{range $cmds}}{{if (and (eq .GroupID "") (or .IsAvailableCommand (eq .Name "help")))}}
  {{cmdLabel .}} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

标志:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

全局标志:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

更多帮助主题:{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad (zhName .) .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

使用 "{{.CommandPath}} [command] --help" 查看命令的更多信息。{{end}}
`

// zhHelpTemplate mirrors Cobra's defaultHelpTemplate (long/short then usage).
const zhHelpTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}`
