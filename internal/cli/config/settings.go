// SPDX-License-Identifier: Apache-2.0
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// Key is one setting of config.json: a default a run takes when its own
// flag is not given.
type Key struct {
	Name    string
	Default string
	Meaning string
	// Allowed are the values of an enum; Min and Max bound an integer.
	Allowed []string
	Integer bool
	Min     int
	Max     int
}

// Keys are the settings `framy config` knows, in the order it lists them.
var Keys = []Key{
	{
		Name: "pay", Default: agentapi.PayAuto,
		Meaning: "who pays for a run that names no --pay",
		Allowed: []string{agentapi.PayAuto, agentapi.PayOpenRouter, agentapi.PayOpenAI, agentapi.PayGemini, agentapi.PayXAI, agentapi.PayAlibaba, agentapi.PayElevenLabs, agentapi.PayFal},
	},
	{
		Name: "out", Default: "./framy-out",
		Meaning: "the folder results are downloaded into, relative to where framy runs unless absolute",
	},
	{
		Name: "sheet_frames", Default: "9", Integer: true, Min: 4, Max: 36,
		Meaning: "frames of a clip on its contact sheet",
	},
	{
		Name: "sheet_density", Default: agentapi.DensityMid,
		Meaning: "the cells of a contact sheet: low 192 px, mid 320 px, high 512 px on the long side",
		Allowed: []string{agentapi.DensityLow, agentapi.DensityMid, agentapi.DensityHigh},
	},
}

// LookupKey finds a key by name.
func LookupKey(name string) (Key, bool) {
	for _, k := range Keys {
		if k.Name == name {
			return k, true
		}
	}
	return Key{}, false
}

// KeyNames lists the names of Keys.
func KeyNames() []string {
	out := make([]string, len(Keys))
	for i, k := range Keys {
		out[i] = k.Name
	}
	return out
}

// ValueError is a value a key does not take.
type ValueError struct {
	Key     Key
	Value   string
	Problem string
}

func (e *ValueError) Error() string {
	return fmt.Sprintf("%s cannot be %q: %s", e.Key.Name, e.Value, e.Problem)
}

// Range says what an integer key takes, "4 to 36"; empty for others.
func (k Key) Range() string {
	if !k.Integer {
		return ""
	}
	return fmt.Sprintf("%d to %d", k.Min, k.Max)
}

// Normalize checks v for the key and gives the form it is stored in.
func (k Key) Normalize(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case k.Allowed != nil:
		for _, a := range k.Allowed {
			if strings.EqualFold(v, a) {
				return a, nil
			}
		}
		problem := "it takes " + strings.Join(k.Allowed, ", ")
		if k.Name == "pay" && strings.EqualFold(v, agentapi.PayFreeGone) {
			// The free allowance framy had until 10 December 2026.
			problem = "framy has no free allowance any more, every run goes on your own key; " + problem
		}
		return "", &ValueError{Key: k, Value: v, Problem: problem}
	case k.Integer:
		n, err := strconv.Atoi(v)
		if err != nil || n < k.Min || n > k.Max {
			return "", &ValueError{Key: k, Value: v, Problem: "it takes a whole number from " + k.Range()}
		}
		return strconv.Itoa(n), nil
	default:
		if v == "" || strings.ContainsRune(v, 0) {
			return "", &ValueError{Key: k, Value: v, Problem: "it takes a path"}
		}
		return v, nil
	}
}

// Settings is config.json: the keys set on this machine. Keys it does not
// know (written by a newer CLI) are kept as they are.
type Settings struct {
	values map[string]string
	other  map[string]json.RawMessage
	// Bad are the keys whose value LoadSettingsLenient could not take.
	Bad []*SettingError
}

// SettingError is a value in config.json that its key does not take.
type SettingError struct {
	Path    string
	Key     string
	Problem string
}

func (e *SettingError) Error() string {
	return fmt.Sprintf("%s: %s %s", e.Path, e.Key, e.Problem)
}

// LoadSettings reads config.json. A missing file is all defaults; a value a
// key does not take is a *SettingError that names the key, never quietly
// the default.
func LoadSettings(path string) (*Settings, error) {
	s, err := loadSettings(path)
	if err != nil {
		return nil, err
	}
	if len(s.Bad) > 0 {
		return nil, s.Bad[0]
	}
	return s, nil
}

// LoadSettingsLenient reads config.json for framy config, which must be
// able to repair it: a value its key does not take is kept as it is, in
// Bad, and its key reads as the default until set or unset. A file that is
// not a JSON object is still an error.
func LoadSettingsLenient(path string) (*Settings, error) {
	return loadSettings(path)
}

func loadSettings(path string) (*Settings, error) {
	s := &Settings{values: map[string]string{}, other: map[string]json.RawMessage{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	for name, msg := range raw {
		k, ok := LookupKey(name)
		if !ok {
			s.other[name] = msg
			continue
		}
		bad := func(problem string) {
			s.other[name] = msg
			s.Bad = append(s.Bad, &SettingError{Path: path, Key: name, Problem: problem})
		}
		var v string
		if k.Integer {
			var n json.Number
			d := json.NewDecoder(bytes.NewReader(msg))
			d.UseNumber()
			if err := d.Decode(&n); err != nil {
				bad("is not a number")
				continue
			}
			v = n.String()
		} else if err := json.Unmarshal(msg, &v); err != nil {
			bad("is not text")
			continue
		}
		norm, err := k.Normalize(v)
		if err != nil {
			var ve *ValueError
			if errors.As(err, &ve) {
				bad(fmt.Sprintf("cannot be %q: %s", ve.Value, ve.Problem))
			} else {
				bad(err.Error())
			}
			continue
		}
		s.values[name] = norm
	}
	sort.Slice(s.Bad, func(i, j int) bool { return s.Bad[i].Key < s.Bad[j].Key })
	return s, nil
}

// BadValue is the problem config.json has with the key, or "".
func (s *Settings) BadValue(name string) string {
	for _, b := range s.Bad {
		if b.Key == name {
			return b.Problem
		}
	}
	return ""
}

// Get is the key's value and whether config.json sets it; the default when
// it does not.
func (s *Settings) Get(name string) (string, bool) {
	if v, ok := s.values[name]; ok {
		return v, true
	}
	k, _ := LookupKey(name)
	return k.Default, false
}

// Set checks and sets a key.
func (s *Settings) Set(name, value string) (string, error) {
	k, ok := LookupKey(name)
	if !ok {
		return "", fmt.Errorf("no setting %q", name)
	}
	v, err := k.Normalize(value)
	if err != nil {
		return "", err
	}
	s.values[name] = v
	s.forgetBad(name)
	return v, nil
}

// Unset returns a key to its default.
func (s *Settings) Unset(name string) {
	delete(s.values, name)
	s.forgetBad(name)
}

func (s *Settings) forgetBad(name string) {
	if s.BadValue(name) == "" {
		return
	}
	delete(s.other, name)
	kept := s.Bad[:0]
	for _, b := range s.Bad {
		if b.Key != name {
			kept = append(kept, b)
		}
	}
	s.Bad = kept
}

// Pay is the default payer.
func (s *Settings) Pay() string { v, _ := s.Get("pay"); return v }

// Out is the folder results go to.
func (s *Settings) Out() string { v, _ := s.Get("out"); return v }

// SheetFrames is the frames of a clip's sheet.
func (s *Settings) SheetFrames() int {
	v, _ := s.Get("sheet_frames")
	n, _ := strconv.Atoi(v)
	return n
}

// SheetDensity is the density of a sheet.
func (s *Settings) SheetDensity() string { v, _ := s.Get("sheet_density"); return v }

// Save writes config.json. It holds no secret, so others may read it.
func (s *Settings) Save(path string) error {
	out := make(map[string]any, len(s.values)+len(s.other))
	for k, v := range s.other {
		out[k] = v
	}
	for name, v := range s.values {
		if k, _ := LookupKey(name); k.Integer {
			n, _ := strconv.Atoi(v)
			out[name] = n
			continue
		}
		out[name] = v
	}
	return writeJSON(path, out, 0o644)
}
