// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

var configCmd = &Command{
	Name:    "config",
	Summary: "Get, set or list this machine's defaults: the payer, the output folder, the sheet",
	Usage:   "framy config list | get <key> | set <key> <value> | unset <key>",
	Example: "framy config set pay openrouter",
	Repeat:  true,
	MinArgs: 1,
	MaxArgs: 3,
	Setup: func(fs *flag.FlagSet) Runner {
		return runConfig
	},
}

func runConfig(ctx context.Context, x *Exec) (any, error) {
	verb, rest := x.Args[0], x.Args[1:]
	want := map[string]int{"list": 0, "get": 1, "set": 2, "unset": 1}
	n, ok := want[verb]
	if !ok {
		return nil, usageError("config has no %q; it takes list, get, set or unset", verb)
	}
	if len(rest) != n {
		return nil, usageError("wrong number of arguments; usage: %s", x.Cmd.Usage)
	}
	p, err := x.Paths()
	if err != nil {
		return nil, err
	}
	// Leniently, so that set and unset can repair a value this CLI does
	// not take, which a newer CLI may have written.
	s, err := config.LoadSettingsLenient(p.Settings())
	if err != nil {
		f := fail(agentapi.ErrConfigUnreadable, "%v; fix or delete the file", err)
		f.noHint = true
		return nil, f
	}
	if verb == "list" {
		out := configList{Path: p.Settings()}
		for _, k := range config.Keys {
			out.Settings = append(out.Settings, settingOf(s, k))
		}
		return out, nil
	}
	k, ok := config.LookupKey(rest[0])
	if !ok {
		return nil, usageError("no setting %q; the settings are %s", rest[0], strings.Join(config.KeyNames(), ", ")).
			hint("framy config list").with(agentapi.ExtraKeys, config.KeyNames())
	}
	switch verb {
	case "set":
		if _, err := s.Set(k.Name, rest[1]); err != nil {
			var ve *config.ValueError
			if errors.As(err, &ve) {
				f := usageError("%s", err.Error()).hint("framy config list")
				f.Field = k.Name
				for _, a := range k.Allowed {
					f.Allowed = append(f.Allowed, a)
				}
				if k.Integer {
					f.Min, f.Max = ptr(float64(k.Min)), ptr(float64(k.Max))
				}
				return nil, f
			}
			return nil, err
		}
	case "unset":
		s.Unset(k.Name)
	}
	if verb == "set" || verb == "unset" {
		if err := s.Save(p.Settings()); err != nil {
			return nil, fmt.Errorf("write %s: %w", p.Settings(), err)
		}
	}
	return settingOf(s, k), nil
}

// setting is one key with its value, and whether this machine set it.
type setting struct {
	Key     string   `json:"key"`
	Value   string   `json:"value"`
	Set     bool     `json:"set"`
	Default string   `json:"default"`
	Allowed []string `json:"allowed,omitempty"`
	Range   string   `json:"range,omitempty"`
	Meaning string   `json:"meaning"`
	// Problem is what is wrong with the value config.json has for the key,
	// which reads as the default until it is set or unset.
	Problem string `json:"problem,omitempty"`
}

func settingOf(s *config.Settings, k config.Key) setting {
	v, set := s.Get(k.Name)
	return setting{Key: k.Name, Value: v, Set: set, Default: k.Default, Allowed: k.Allowed, Range: k.Range(), Meaning: k.Meaning,
		Problem: s.BadValue(k.Name)}
}

func (s setting) writeText(w io.Writer) { fmt.Fprintln(w, s.Value) }

type configList struct {
	Path     string    `json:"path"`
	Settings []setting `json:"settings"`
}

func (c configList) writeText(w io.Writer) {
	width := 0
	for _, s := range c.Settings {
		width = max(width, len(s.Key))
	}
	for _, s := range c.Settings {
		note := "default"
		if s.Set {
			note = "set"
		}
		if s.Problem != "" {
			note = "default; config.json's value " + s.Problem
		}
		fmt.Fprintf(w, "%-*s  %s  (%s)\n", width, s.Key, s.Value, note)
	}
	fmt.Fprintf(w, "\nin %s\n", c.Path)
}
