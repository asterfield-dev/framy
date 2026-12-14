// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
)

// registry is the CLI's commands in the order `framy help` lists them,
// which is the order of docs/agents.md, Commands. A new command is a file
// of its own with a *Command, and a line here. It is filled in init
// because help lists the registry it is in.
var registry []*Command

func init() {
	registry = []*Command{
		loginCmd,
		logoutCmd,
		statusCmd,
		fieldsCmd,
		modelsCmd,
		modelCmd,
		pickCmd,
		quoteCmd,
		imageCmd,
		videoCmd,
		speechCmd,
		voicesCmd,
		waitCmd,
		getCmd,
		jobsCmd,
		cancelCmd,
		againCmd,
		varyCmd,
		sheetCmd,
		depthCmd,
		openCmd,
		skillCmd,
		updateCmd,
		doctorCmd,
		configCmd,
		versionCmd,
		helpCmd,
	}
}

func lookup(name string) *Command {
	for _, c := range registry {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var helpCmd = &Command{
	Name:    "help",
	Summary: "List the commands, or explain one",
	Usage:   "framy help [command]",
	Example: "framy help login",
	Repeat:  true,
	MaxArgs: 1,
	Setup: func(fs *flag.FlagSet) Runner {
		return func(ctx context.Context, x *Exec) (any, error) {
			if len(x.Args) == 1 {
				c := lookup(x.Args[0])
				if c == nil {
					return nil, usageError("framy has no command %q", x.Args[0]).hint("framy help")
				}
				cfs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
				cfs.Bool("json", false, "print JSON even on a terminal")
				c.Setup(cfs)
				return commandHelp(c, cfs), nil
			}
			h := helpOut{Version: x.Env.Build.Version}
			for _, c := range registry {
				h.Commands = append(h.Commands, helpLine{Name: c.Name, Summary: c.Summary, Usage: c.Usage})
			}
			return h, nil
		}
	},
}

type helpLine struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Usage   string `json:"usage"`
}

type helpOut struct {
	Version  string     `json:"version"`
	Commands []helpLine `json:"commands"`
}

func (h helpOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "framy %s makes images, videos and speech with many AI models, for agents first.\n\nCommands:\n", h.Version)
	width := 0
	for _, c := range h.Commands {
		width = max(width, len(c.Name))
	}
	for _, c := range h.Commands {
		fmt.Fprintf(w, "  %-*s  %s\n", width, c.Name, c.Summary)
	}
	fmt.Fprintln(w, "\nRun framy <command> --help for its flags and an example. Output is JSON when stdout is not a terminal, or with --json.")
}

type flagHelp struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default,omitempty"`
	Usage   string `json:"usage"`
}

type commandHelpOut struct {
	Name    string     `json:"name"`
	Summary string     `json:"summary"`
	Usage   string     `json:"usage"`
	Flags   []flagHelp `json:"flags"`
	// Fields are the flags of a run's fields, named only: each takes a
	// value of its field, which framy fields explains.
	Fields     []string `json:"field_flags,omitempty"`
	FieldsNote string   `json:"field_flags_note,omitempty"`
	Example    string   `json:"example"`
}

const fieldFlagsNote = "each takes a value of its field; framy model <id> says which ones a model takes and their values, framy fields what they mean"

func commandHelp(c *Command, fs *flag.FlagSet) commandHelpOut {
	h := commandHelpOut{Name: c.Name, Summary: c.Summary, Usage: c.Usage, Example: c.Example, Flags: []flagHelp{}}
	fs.VisitAll(func(f *flag.Flag) {
		if _, ok := f.Value.(*fieldFlag); ok {
			h.Fields, h.FieldsNote = append(h.Fields, dashed(f.Name)), fieldFlagsNote
			return
		}
		typ, usage := flag.UnquoteUsage(f)
		if typ == "" {
			typ = "bool"
		}
		def := f.DefValue
		if (typ == "bool" && def == "false") || def == "" || def == "0" || def == "0s" {
			def = ""
		}
		h.Flags = append(h.Flags, flagHelp{Name: dashed(f.Name), Type: typ, Default: def, Usage: usage})
	})
	return h
}

// dashed is a flag as a person writes it: -o, --out.
func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

func (h commandHelpOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "%s\n\nUsage:\n  %s\n", h.Summary, h.Usage)
	if len(h.Flags) > 0 {
		fmt.Fprintln(w, "\nFlags:")
		width := 0
		names := make([]string, len(h.Flags))
		for i, f := range h.Flags {
			names[i] = f.Name
			if f.Type != "bool" {
				names[i] += " " + f.Type
			}
			width = max(width, len(names[i]))
		}
		for i, f := range h.Flags {
			line := fmt.Sprintf("  %-*s  %s", width, names[i], f.Usage)
			if f.Default != "" {
				line += " (default " + f.Default + ")"
			}
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
	}
	if len(h.Fields) > 0 {
		fmt.Fprintf(w, "\nFlags of fields (%s):\n", h.FieldsNote)
		line := " "
		for _, n := range h.Fields {
			if len(line)+1+len(n) > 100 {
				fmt.Fprintln(w, line)
				line = " "
			}
			line += " " + n
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "\nExample:\n  %s\n", h.Example)
}
