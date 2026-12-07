// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Vocabulary is catalog/fields.yaml: the one set of names every model is
// described in for agents (docs/agents.md, Fields), and how each maps to
// the catalog's own parameters. One name means one thing on every model;
// Map describes an offer in it, Settings turns a run's fields into the
// offer's settings, and FieldsOf turns them back.
type Vocabulary struct {
	Fields []VocabField `yaml:"fields"`
	Roles  []VocabRole  `yaml:"roles"`
	// LeftOut are parameters mapped to nothing on purpose: a card lists them
	// under unmapped, and the sync does not log them.
	LeftOut []KnownUnmapped `yaml:"unmapped"`
}

// VocabField is one field of the vocabulary.
type VocabField struct {
	Name    string `yaml:"name"`
	Flag    string `yaml:"flag"`
	Kinds   []Kind `yaml:"kinds"`
	Type    string `yaml:"type"`
	Unit    string `yaml:"unit"`
	Meaning string `yaml:"meaning"`
	// Min and Max bound a field whose parameter only says the model takes
	// it, as OpenRouter's seed, a boolean, does.
	Min *float64 `yaml:"min"`
	Max *float64 `yaml:"max"`
	// Values are the vocabulary's values of an enum, in order, where it has
	// a closed set: a model takes a part of them, and a value of a parameter
	// outside them is not mapped.
	Values []string `yaml:"values"`
	// Several: a run makes more results than one call of the model does as
	// several jobs, up to this many results by kind.
	Several map[Kind]int `yaml:"several"`
	// FastMode: the field is no parameter but the model's faster mode, a
	// model of its own (Traits.Fast).
	FastMode bool `yaml:"fast_mode"`
	// Trait names the trait of a model that names the field's parameter,
	// which maps before the ones listed: effort, the overlay's effort.
	Trait  string     `yaml:"trait"`
	Params []ParamMap `yaml:"params"`
}

// ParamMap is one parameter a field stands for.
type ParamMap struct {
	Param string `yaml:"param"`
	// Part is aspect or res of a size such as 1536x1024.
	Part string `yaml:"part"`
	// Unless: beside any of these the parameter is a duplicate and is not
	// shown.
	Unless []string `yaml:"unless"`
	// Values gives the parameter's value of each of the field's values,
	// where they differ; any other value is the same word.
	Values map[string]any `yaml:"values"`
}

// VocabRole is one role of a run's files.
type VocabRole struct {
	Name    string      `yaml:"name"`
	Flag    string      `yaml:"flag"`
	Media   []string    `yaml:"media"`
	Meaning string      `yaml:"meaning"`
	Params  []RoleParam `yaml:"params"`
}

// RoleParam is a parameter a role is told by: input_references, or one
// value of frame_images.
type RoleParam struct {
	Param string `yaml:"param"`
	Value string `yaml:"value"`
}

// KnownUnmapped is a parameter the vocabulary leaves out on purpose.
type KnownUnmapped struct {
	Param string `yaml:"param"`
	Why   string `yaml:"why"`
}

// Integer is a field type of the vocabulary: a whole number within a range.
const Integer = "integer"

// Parts of a size.
const (
	PartAspect = "aspect"
	PartRes    = "res"
)

// The roles of a run's files, as the vocabulary names them.
const (
	RoleRef   = "ref"
	RoleStart = "start"
	RoleEnd   = "end"
	// RoleSource is "source", the same word as a clip's role in Inputs.
)

// Where the default of a field comes from (OfferField.DefaultFrom).
const (
	// DefaultFromFramy: framy's own default, as the composer's (Defaults).
	DefaultFromFramy = "default"
	// DefaultFromInput: the default follows the shape of the first file.
	DefaultFromInput = "input"
	// DefaultFromProvider: framy sends nothing and the provider decides.
	DefaultFromProvider = "provider"
)

// traitEffort is the one trait that names a field's parameter.
const traitEffort = "effort"

// Codes of a field a run cannot set, as the agent API answers them.
const (
	CodeUnsupportedField = "unsupported_field"
	CodeBadValue         = "bad_value"
	CodeWrongInputs      = "wrong_inputs"
)

// FieldError is why the fields of a run do not fit an offer: a field it
// does not have, or a value it does not take, with the values it does.
type FieldError struct {
	Code  string
	Field string
	// Allowed are the values a bad value's field takes, or Min and Max its
	// range.
	Allowed  []any
	Min, Max *float64
	Message  string
}

func (e *FieldError) Error() string { return e.Message }

func (p *ParamMap) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		p.Param = n.Value
		return nil
	}
	if err := knownKeys(n, "param", "part", "unless", "values"); err != nil {
		return err
	}
	type plain ParamMap
	return n.Decode((*plain)(p))
}

func (p *RoleParam) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		p.Param = n.Value
		return nil
	}
	if err := knownKeys(n, "param", "value"); err != nil {
		return err
	}
	type plain RoleParam
	return n.Decode((*plain)(p))
}

// knownKeys refuses a key a mapping should not have: Node.Decode does not
// keep the decoder's KnownFields.
func knownKeys(n *yaml.Node, keys ...string) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a name or a mapping", n.Line)
	}
	for i := 0; i < len(n.Content); i += 2 {
		if !slices.Contains(keys, n.Content[i].Value) {
			return fmt.Errorf("line %d: field %s not found", n.Content[i].Line, n.Content[i].Value)
		}
	}
	return nil
}

var fieldName = regexp.MustCompile(`^[a-z][a-z_]*[a-z]$`)

// flagOf is the CLI's flag of a field or a role: --input-detail.
func flagOf(name string) string { return "--" + strings.ReplaceAll(name, "_", "-") }

func (v Vocabulary) validate() error {
	names := map[string]bool{}
	mapped := map[string]string{}
	fast := 0
	claim := func(param, by string) error {
		if prev, ok := mapped[param]; ok && prev != by {
			return fmt.Errorf("fields: parameter %s is mapped by both %s and %s", param, prev, by)
		}
		mapped[param] = by
		return nil
	}
	for _, f := range v.Fields {
		switch {
		case !fieldName.MatchString(f.Name):
			return fmt.Errorf("fields: %q is not a lowercase name", f.Name)
		case names[f.Name]:
			return fmt.Errorf("fields: %s is listed twice", f.Name)
		case f.Flag != flagOf(f.Name):
			return fmt.Errorf("fields: %s has the flag %q, not %s", f.Name, f.Flag, flagOf(f.Name))
		case len(f.Kinds) == 0 || slices.ContainsFunc(f.Kinds, func(k Kind) bool { return !k.valid() }):
			return fmt.Errorf("fields: %s needs kinds: image, video or speech", f.Name)
		case !slices.Contains([]string{Enum, Range, Integer, Boolean, Text}, f.Type):
			return fmt.Errorf("fields: %s has the type %q", f.Name, f.Type)
		case strings.TrimSpace(f.Meaning) == "" || strings.ContainsRune(f.Meaning, '\u2014'):
			return fmt.Errorf("fields: %s needs a meaning without an em dash", f.Name)
		case (f.Min != nil || f.Max != nil) && (f.Min == nil || f.Max == nil || *f.Min > *f.Max || (f.Type != Integer && f.Type != Range)):
			return fmt.Errorf("fields: %s: min and max bound a range or an integer, min <= max", f.Name)
		case f.FastMode && (f.Type != Boolean || len(f.Params) > 0):
			return fmt.Errorf("fields: %s is the fast mode, a boolean with no parameter", f.Name)
		case f.Trait != "" && (f.Trait != traitEffort || slices.ContainsFunc(v.Fields, func(g VocabField) bool { return g.Trait == f.Trait && g.Name != f.Name })):
			return fmt.Errorf("fields: %s: trait is %s, on one field", f.Name, traitEffort)
		case !f.FastMode && len(f.Params) == 0:
			return fmt.Errorf("fields: %s maps no parameter", f.Name)
		case len(f.Values) > 0 && f.Type != Enum:
			return fmt.Errorf("fields: %s: values are an enum's", f.Name)
		}
		for k, n := range f.Several {
			if !k.valid() || n < 1 {
				return fmt.Errorf("fields: %s: several is a count above 0 by kind", f.Name)
			}
		}
		names[f.Name] = true
		if f.FastMode {
			fast++
		}
		parts := map[string]bool{}
		for _, p := range f.Params {
			switch {
			case p.Param == "":
				return fmt.Errorf("fields: %s maps a parameter with no name", f.Name)
			case p.Part != "" && p.Part != PartAspect && p.Part != PartRes:
				return fmt.Errorf("fields: %s: part is %s or %s", f.Name, PartAspect, PartRes)
			case len(p.Values) > 0 && f.Type != Enum:
				return fmt.Errorf("fields: %s: values map the words of an enum", f.Name)
			}
			by := f.Name
			if p.Part != "" {
				// A size is both parts, each mapped by one field.
				if parts[p.Part] {
					return fmt.Errorf("fields: %s maps the part %s twice", f.Name, p.Part)
				}
				parts[p.Part] = true
				by = "a size's parts"
			}
			if err := claim(p.Param, by); err != nil {
				return err
			}
			for word := range p.Values {
				if len(f.Values) > 0 && !slices.Contains(f.Values, word) {
					return fmt.Errorf("fields: %s: %s is not one of its values", f.Name, word)
				}
			}
		}
	}
	if fast > 1 {
		return errors.New("fields: more than one field is the fast mode")
	}
	for _, r := range v.Roles {
		switch {
		case !fieldName.MatchString(r.Name):
			return fmt.Errorf("roles: %q is not a lowercase name", r.Name)
		case names[r.Name]:
			return fmt.Errorf("roles: %s is a field's name too", r.Name)
		case r.Flag != flagOf(r.Name):
			return fmt.Errorf("roles: %s has the flag %q, not %s", r.Name, r.Flag, flagOf(r.Name))
		case len(r.Media) == 0 || slices.ContainsFunc(r.Media, func(m string) bool { return !slices.Contains([]string{"image", "video", "audio"}, m) }):
			return fmt.Errorf("roles: %s takes image, video or audio", r.Name)
		case strings.TrimSpace(r.Meaning) == "" || strings.ContainsRune(r.Meaning, '\u2014'):
			return fmt.Errorf("roles: %s needs a meaning without an em dash", r.Name)
		}
		names[r.Name] = true
		for _, p := range r.Params {
			if p.Param == "" {
				return fmt.Errorf("roles: %s maps a parameter with no name", r.Name)
			}
			if err := claim(p.Param, "roles"); err != nil {
				return err
			}
		}
	}
	for _, u := range v.LeftOut {
		if u.Param == "" || strings.TrimSpace(u.Why) == "" {
			return errors.New("fields: an unmapped parameter needs its name and why")
		}
		if by, ok := mapped[u.Param]; ok {
			return fmt.Errorf("fields: %s is unmapped and mapped by %s", u.Param, by)
		}
	}
	return nil
}

// Field is the vocabulary's field of that name.
func (v Vocabulary) Field(name string) (VocabField, bool) {
	i := slices.IndexFunc(v.Fields, func(f VocabField) bool { return f.Name == name })
	if i < 0 {
		return VocabField{}, false
	}
	return v.Fields[i], true
}

// known reports whether a parameter is one the vocabulary leaves out on
// purpose.
func (v Vocabulary) known(param string) bool {
	return slices.ContainsFunc(v.LeftOut, func(u KnownUnmapped) bool { return u.Param == param })
}

// roleParams are the parameters the roles are told by.
func (v Vocabulary) roleParams() map[string]bool {
	out := map[string]bool{}
	for _, r := range v.Roles {
		for _, p := range r.Params {
			out[p.Param] = true
		}
	}
	return out
}

// OfferFields is an offer in the vocabulary's words: the fields it has, the
// roles of the files it takes, and what of its parameters maps to nothing.
type OfferFields struct {
	Fields []OfferField
	// Roles are the roles of the files the offer takes, in the
	// vocabulary's order.
	Roles []string
	// Hidden are parameters left out as duplicates of others, such as Veo's
	// size beside aspect_ratio and resolution.
	Hidden []string
	// Unmapped are parameters no field or role maps, by the offer's own
	// names, and "name=value" for a value of a mapped one that the field
	// has no word for. Known are those the vocabulary leaves out on
	// purpose.
	Unmapped []string
	Known    []string
	// Unsendable are parameters a field maps that the offer cannot send
	// now: a video's own setting on OpenRouter while the catalog does not
	// know its one upstream, which the setting goes under (Route.Upstream).
	// No field stands for them until it does.
	Unsendable []string

	sizes []sizePair
}

// OfferField is one field of an offer.
type OfferField struct {
	Name string
	// Type is enum, range, integer, boolean or text, as the offer takes the
	// field.
	Type     string
	Values   []any
	Min, Max *float64
	// Default is what a run that leaves the field gets: framy's default
	// (Defaults), as on the site, or nil when the provider decides.
	// DefaultFrom says which (DefaultFromFramy, DefaultFromInput, where
	// Default is the one with no file, or DefaultFromProvider).
	Default     any
	DefaultFrom string
	// Only is when the field applies: every field named has one of the
	// values listed, as set or as its default. Needs is the same for one
	// value of the field, by its text: background transparent needs format
	// png or webp (Param.Needs).
	Only  map[string][]any
	Needs map[string]map[string][]any
	// Required: a run that leaves the field out is refused. A voice's own
	// voice is one, where the offer names no default: OpenRouter takes a
	// run without it only where the maker has one, and Google none
	// (docs/research/voice).
	Required bool
	// Param is the offer's parameter, and Part which part of a size it is;
	// Param is empty for the fast mode and for a count the offer makes in
	// several jobs.
	Param string
	Part  string

	words map[string]any
}

type sizePair struct {
	aspect, res string
	value       any
}

// Field is the offer's field of that name.
func (o OfferFields) Field(name string) (OfferField, bool) {
	i := slices.IndexFunc(o.Fields, func(f OfferField) bool { return f.Name == name })
	if i < 0 {
		return OfferField{}, false
	}
	return o.Fields[i], true
}

// Names are the offer's fields by name.
func (o OfferFields) Names() []string {
	out := make([]string, len(o.Fields))
	for i, f := range o.Fields {
		out[i] = f.Name
	}
	return out
}

// Sizes are the pairs of aspect and res of an offer that takes a size, as
// it lists them; nil for any other.
func (o OfferFields) Sizes() [][2]string {
	var out [][2]string
	for _, s := range o.sizes {
		out = append(out, [2]string{s.aspect, s.res})
	}
	return out
}

// offerParams are the offer's parameters and those a route of it lists
// beside them.
func offerParams(of Offer) map[string]Param {
	out := maps.Clone(of.Params)
	if out == nil {
		out = map[string]Param{}
	}
	for _, r := range of.Routes {
		for name, p := range r.Params {
			if _, ok := out[name]; !ok {
				out[name] = p
			}
		}
	}
	return out
}

// Map describes the offer of model m in the vocabulary.
func (v Vocabulary) Map(m Model, of Offer) OfferFields {
	params := offerParams(of)
	if _, ok := params[LanguageParam]; !ok && TakesLanguage(m, of) {
		params[LanguageParam] = Param{Type: Text}
	}
	if onlyRaw(of, params) {
		// There is nothing to choose.
		delete(params, speechFormatParam)
	}
	used := map[string]bool{}
	var out OfferFields
	def := Defaults(of, 0)
	// A default that differs at other shapes follows the first file.
	tall, wide := Defaults(of, 0.5), Defaults(of, 2)
	follows := func(param string) bool {
		return !sameValue(tall[param], def[param]) || !sameValue(wide[param], def[param])
	}
	hide := func(param string) {
		if !slices.Contains(out.Hidden, param) {
			out.Hidden = append(out.Hidden, param)
		}
	}
	var sizeFields []int
	for _, vf := range v.Fields {
		if vf.FastMode {
			if m.Traits.Fast != "" || m.Traits.FastOf != "" {
				// The fast model runs only fast.
				f := OfferField{Name: vf.Name, Type: Boolean, Values: []any{false, true}, Default: false, DefaultFrom: DefaultFromFramy}
				if m.Traits.FastOf != "" {
					f.Values, f.Default = []any{true}, true
				}
				out.Fields = append(out.Fields, f)
			}
			continue
		}
		found := false
		for _, pm := range v.paramsOf(vf, m) {
			p, ok := params[pm.Param]
			if !ok || (pm.Part == "" && used[pm.Param]) {
				// A trait may name a parameter another field maps.
				continue
			}
			if !sendable(of, p) {
				used[pm.Param] = true
				out.Unsendable = append(out.Unsendable, pm.Param)
				continue
			}
			if slices.ContainsFunc(pm.Unless, func(other string) bool { _, has := params[other]; return has }) {
				used[pm.Param] = true
				hide(pm.Param)
				continue
			}
			if found {
				// A second parameter of the same field on one offer: one name
				// cannot mean both.
				continue
			}
			f, unknown, ok := v.mapParam(vf, pm, p, of)
			if !ok {
				continue
			}
			for _, word := range unknown {
				out.Unmapped = append(out.Unmapped, pm.Param+"="+word)
			}
			used[pm.Param] = true
			found = true
			if pm.Part != "" {
				out.sizes = sizePairs(of.Kind, p.Values)
				sizeFields = append(sizeFields, len(out.Fields))
			} else if d, ok := def[pm.Param]; ok {
				f.Default, _ = f.word(d)
				f.DefaultFrom = DefaultFromFramy
				if follows(pm.Param) {
					f.DefaultFrom = DefaultFromInput
				}
			} else if len(p.Only) > 0 {
				// A field that goes only with another has the default it takes
				// once it goes.
				chosen := map[string]any{}
				for other, values := range p.Only {
					chosen[other] = values[0]
				}
				if d, ok := defaults(of, 0, chosen)[pm.Param]; ok {
					f.Default, _ = f.word(d)
					f.DefaultFrom = DefaultFromFramy
				}
			}
			out.Fields = append(out.Fields, f)
		}
		if !found && vf.Several[m.Kind] > 0 {
			// No parameter: every result is a job of its own.
			out.Fields = append(out.Fields, OfferField{
				Name: vf.Name, Type: Integer, Min: ptr(1), Max: ptr(float64(vf.Several[m.Kind])), Default: 1.0, DefaultFrom: DefaultFromFramy,
			})
		}
	}
	// The parts of a size: the pairs the offer lists, the default split.
	for _, i := range sizeFields {
		f := &out.Fields[i]
		f.Values = nil
		for _, s := range out.sizes {
			w := s.aspect
			if f.Part == PartRes {
				w = s.res
			}
			if !slices.ContainsFunc(f.Values, func(x any) bool { return x == w }) {
				f.Values = append(f.Values, w)
			}
		}
		if f.Part == PartRes {
			slices.SortStableFunc(f.Values, func(a, b any) int {
				x, _ := resolutionOf(of.Kind, a)
				y, _ := resolutionOf(of.Kind, b)
				return cmp.Compare(x, y)
			})
		}
		part := func(d map[string]any) string {
			s, _ := pairOf(out.sizes, d["size"])
			if f.Part == PartRes {
				return s.res
			}
			return s.aspect
		}
		if w := part(def); w != "" {
			f.Default, f.DefaultFrom = w, DefaultFromFramy
			if part(tall) != w || part(wide) != w {
				f.DefaultFrom = DefaultFromInput
			}
		}
	}
	for i := range out.Fields {
		if out.Fields[i].Default == nil {
			out.Fields[i].DefaultFrom = DefaultFromProvider
			out.Fields[i].Required = params[out.Fields[i].Param].Required ||
				(of.Kind == Speech && out.Fields[i].Param == VoiceParam && params[VoiceParam].Default == nil)
		}
	}
	// Only and Needs, in the vocabulary's words. A run cannot meet a
	// condition on a parameter no field maps, so a field that goes only with
	// one is not mapped, nor is a value that needs one.
	all := OfferFields{Fields: slices.Clone(out.Fields)}
	var kept []OfferField
	for _, f := range all.Fields {
		p, ok := params[f.Param]
		if !ok || f.Part != "" {
			kept = append(kept, f)
			continue
		}
		if len(p.Only) > 0 {
			only, ok := all.inWords(p.Only)
			if !ok {
				delete(used, f.Param)
				continue
			}
			f.Only = only
		}
		for _, value := range slices.Sorted(maps.Keys(p.Needs)) {
			i := slices.IndexFunc(p.Values, func(x any) bool { return valueText(x) == value })
			if i < 0 {
				continue
			}
			w, ok := f.word(p.Values[i])
			if !ok {
				continue
			}
			needs, ok := all.inWords(p.Needs[value])
			if !ok {
				f.Values = slices.DeleteFunc(slices.Clone(f.Values), func(x any) bool { return sameValue(x, w) })
				out.Unmapped = append(out.Unmapped, f.Param+"="+value)
				continue
			}
			if f.Needs == nil {
				f.Needs = map[string]map[string][]any{}
			}
			f.Needs[valueText(w)] = needs
		}
		kept = append(kept, f)
	}
	out.Fields = kept
	for name := range v.roleParams() {
		if _, ok := params[name]; ok {
			used[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(params)) {
		switch {
		case used[name]:
		case v.known(name):
			out.Known = append(out.Known, name)
		default:
			out.Unmapped = append(out.Unmapped, name)
		}
	}
	slices.Sort(out.Unmapped)
	out.Roles = rolesOf(m, of)
	return out
}

func ptr(f float64) *float64 { return &f }

// inWords turns a condition on parameters into one on the fields that map
// them, or false when a parameter named has no field.
func (o OfferFields) inWords(cond map[string][]any) (map[string][]any, bool) {
	out := map[string][]any{}
	for other, values := range cond {
		j := slices.IndexFunc(o.Fields, func(g OfferField) bool { return g.Param == other && g.Part == "" })
		if j < 0 {
			return nil, false
		}
		for _, x := range values {
			if w, ok := o.Fields[j].word(x); ok {
				out[o.Fields[j].Name] = append(out[o.Fields[j].Name], w)
			}
		}
	}
	return out, true
}

// sendable reports whether the adapter can send the parameter: a video's
// own setting on OpenRouter (Passthrough) goes under the tag of its one
// upstream, and the adapter refuses it while the catalog names none.
func sendable(of Offer, p Param) bool {
	if !p.Passthrough || of.Kind != Video || of.Provider != OpenRouter {
		return true
	}
	return len(of.Routes) == 1 && of.Routes[0].Upstream != ""
}

// paramsOf are the parameters a field may stand for on model m: the one its
// trait names first, as the overlay's effort does, then the ones listed.
func (v Vocabulary) paramsOf(vf VocabField, m Model) []ParamMap {
	if vf.Trait != traitEffort || m.Traits.Effort == nil {
		return vf.Params
	}
	name := m.Traits.Effort.Parameter
	first := ParamMap{Param: name}
	if i := slices.IndexFunc(vf.Params, func(pm ParamMap) bool { return pm.Param == name }); i >= 0 {
		first = vf.Params[i]
	}
	return append([]ParamMap{first}, slices.DeleteFunc(slices.Clone(vf.Params), func(pm ParamMap) bool { return pm.Param == name })...)
}

// mapParam describes one parameter as the field vf. unknown lists the
// parameter's values the field has no word for; ok is false when the
// parameter's form does not fit the field at all.
func (v Vocabulary) mapParam(vf VocabField, pm ParamMap, p Param, of Offer) (OfferField, []string, bool) {
	f := OfferField{Name: vf.Name, Param: pm.Param, Part: pm.Part, words: pm.Values}
	var unknown []string
	switch {
	case pm.Part != "":
		if p.Type != Enum || len(sizePairs(of.Kind, p.Values)) == 0 {
			return f, nil, false
		}
		f.Type = Enum
	case vf.Type == Text && p.Type != Enum:
		if p.Type != Text {
			return f, nil, false
		}
		f.Type = Text
	case vf.Type == Boolean:
		if p.Type != Boolean {
			return f, nil, false
		}
		f.Type, f.Values = Boolean, []any{false, true}
	case p.Type == Enum:
		f.Type = Enum
		for _, x := range p.Values {
			if of.Kind == Speech && pm.Param == speechFormatParam && x == rawFormat {
				continue
			}
			w, ok := f.word(x)
			if !ok || (len(vf.Values) > 0 && !slices.Contains(vf.Values, fmt.Sprint(w))) {
				unknown = append(unknown, valueText(x))
				continue
			}
			f.Values = append(f.Values, w)
		}
		if len(vf.Values) > 0 {
			slices.SortStableFunc(f.Values, func(a, b any) int {
				return slices.Index(vf.Values, fmt.Sprint(a)) - slices.Index(vf.Values, fmt.Sprint(b))
			})
		}
		if len(f.Values) == 0 {
			return f, unknown, false
		}
	case p.Type == Range && (vf.Type == Integer || vf.Type == Range || vf.Type == Enum):
		if p.Min == nil || p.Max == nil {
			return f, nil, false
		}
		f.Type, f.Min, f.Max = Range, ptr(*p.Min), ptr(*p.Max)
		if vf.Type == Integer {
			f.Type = Integer
		}
		if vf.Min != nil {
			f.Min, f.Max = ptr(math.Max(*f.Min, *vf.Min)), ptr(math.Min(*f.Max, *vf.Max))
		}
		if n := vf.Several[of.Kind]; n > 0 {
			// A run makes at most several results, as many calls as it takes.
			f.Min, f.Max = ptr(1), ptr(float64(n))
		}
	case p.Type == Boolean && vf.Type == Integer && vf.Min != nil:
		// The parameter only says the model takes it.
		f.Type, f.Min, f.Max = Integer, ptr(*vf.Min), ptr(*vf.Max)
	default:
		return f, nil, false
	}
	return f, unknown, true
}

// word is the field's value of a parameter's value: its word where the
// vocabulary gives one, else the value itself, unless that is a word for
// another value.
func (f OfferField) word(x any) (any, bool) {
	if len(f.words) > 0 {
		for _, w := range slices.Sorted(maps.Keys(f.words)) {
			if sameValue(f.words[w], x) {
				return w, true
			}
		}
		if s, ok := x.(string); ok {
			if _, taken := f.words[s]; taken {
				return nil, false
			}
		}
	}
	if n, ok := x.(int); ok {
		return float64(n), true
	}
	return x, true
}

// param is the parameter's value of one of the field's values.
func (f OfferField) param(w any) any {
	if s, ok := w.(string); ok {
		if x, ok := f.words[s]; ok {
			return x
		}
	}
	return w
}

// rolesOf are the roles of the files an offer takes.
func rolesOf(m Model, of Offer) []string {
	in := InputsOf(m, of)
	var out []string
	if (in.Images != nil && in.Images.Refs > 0) || (in.Videos != nil && in.Videos.Role == RoleReference) || (in.Audio != nil && in.Audio.Role == RoleReference) {
		out = append(out, RoleRef)
	}
	if in.Images != nil && in.Images.Frames > 0 {
		out = append(out, RoleStart)
	}
	if in.Images != nil && in.Images.Frames > 1 {
		out = append(out, RoleEnd)
	}
	if (in.Videos != nil && in.Videos.Role == RoleSource) || (in.Audio != nil && in.Audio.Role == RoleSource) {
		out = append(out, RoleSource)
	}
	return out
}

// sizePairs reads sizes such as 1536x1024 as pairs of aspect and res.
func sizePairs(kind Kind, values []any) []sizePair {
	var out []sizePair
	for _, v := range values {
		w, h, ok := sizeOf(v)
		if !ok {
			continue
		}
		out = append(out, sizePair{aspect: aspectName(w, h), res: resName(kind, w, h), value: v})
	}
	return out
}

func pairOf(pairs []sizePair, v any) (sizePair, bool) {
	i := slices.IndexFunc(pairs, func(s sizePair) bool { return sameValue(s.value, v) })
	if i < 0 {
		return sizePair{}, false
	}
	return pairs[i], true
}

// aspects are the shapes people name, which a size is called by when it is
// within 1% of one: 1680x720 is 21:9, not 7:3.
var aspects = []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9", "9:21", "1:4", "4:1", "1:8", "8:1"}

func aspectName(w, h float64) string {
	r := w / h
	for _, a := range aspects {
		if x, _ := ratioOf(a); math.Abs(x/r-1) < 0.01 {
			return a
		}
	}
	g := new(big.Int).GCD(nil, nil, big.NewInt(int64(w)), big.NewInt(int64(h))).Int64()
	if g == 0 {
		g = 1
	}
	return fmt.Sprintf("%d:%d", int64(w)/g, int64(h)/g)
}

// resLevels are the levels of a picture's detail, by its long side.
var resLevels = []struct {
	name string
	side float64
}{{"512", 512}, {"768", 768}, {"1K", 1024}, {"1.5K", 1536}, {"2K", 2048}, {"4K", 4096}}

// resName is the level of a size: a picture by its long side, the nearest
// level, and a video by its short side, as 720p.
func resName(kind Kind, w, h float64) string {
	if kind == Video {
		short := math.Min(w, h)
		if short >= 2160 {
			return "4K"
		}
		return strconv.Itoa(int(short)) + "p"
	}
	long := math.Max(w, h)
	best, bestD := "", math.Inf(1)
	for _, l := range resLevels {
		if d := math.Abs(math.Log(long / l.side)); d < bestD {
			best, bestD = l.name, d
		}
	}
	return best
}

// RunFiles is what of a run's files its settings depend on: how many in
// each role, and the shape of the first picture or clip, width over
// height, 0 when there is none.
type RunFiles struct {
	Roles map[string]int
	Shape float64
	// OwnVoice: a voice run speaks with a voice the person keeps at the
	// provider, not with one of the model's.
	OwnVoice bool
}

// Settings turns the fields a run sets into the offer's own settings, and
// the frames among its files into frame_images. It refuses a field the
// offer does not have (unsupported_field), a value it does not take
// (bad_value, with the values it takes), a field whose condition (Only) the
// run does not meet (unsupported_field) and a value whose condition (Needs)
// it does not (bad_value, with the values that meet it), never dropping
// any. Every error is a *FieldError.
//
// Settings is one step of a run, and Resolve takes every step in the
// composer's order; a caller that runs a job uses Resolve. Settings alone:
//
//   - fills no default: a field left out is not in the result (Fill, with
//     the shape of the first file, or the free plan's settings);
//   - checks count and leaves it out, since it is not a setting of one job
//     (Jobs splits it);
//   - takes fast only as a fast model's own value: fast on a model whose
//     fast mode is another model is bad_value until the run moves there
//     (FastOffer);
//   - checks no free plan's locks, and no file but the frames: the roles,
//     counts and lengths are Inputs.Check's;
//   - picks the res of a size set by aspect alone without saying which
//     (FieldsOf reads it back).
func (v Vocabulary) Settings(m Model, of Offer, fields map[string]any, files RunFiles) (map[string]any, error) {
	om := v.Map(m, of)
	out := map[string]any{}
	parts := map[string]any{}
	chosen := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		val := fields[name]
		if val == nil {
			continue
		}
		vf, known := v.Field(name)
		f, has := om.Field(name)
		switch {
		case !known:
			return nil, &FieldError{Code: CodeUnsupportedField, Field: name, Message: name + " is not a field; framy fields lists them"}
		case !has:
			return nil, &FieldError{Code: CodeUnsupportedField, Field: name, Message: fmt.Sprintf("%s has no %s", m.ID, name)}
		}
		w, err := f.check(val)
		if err != nil {
			return nil, err
		}
		if s, ok := w.(string); ok && name == LanguageParam && f.Type == Text && !languageTag.MatchString(s) {
			return nil, &FieldError{Code: CodeBadValue, Field: name,
				Message: fmt.Sprintf("%s takes a language tag, such as en or pt-BR, not %q", flagOf(name), s)}
		}
		chosen[name] = w
		switch {
		case vf.FastMode:
			if w == true && m.Traits.FastOf == "" {
				return nil, &FieldError{Code: CodeBadValue, Field: name, Allowed: []any{false},
					Message: fmt.Sprintf("%s runs fast as %s; Resolve moves the run there", m.ID, m.Traits.Fast)}
			}
			if w == false && m.Traits.FastOf != "" {
				return nil, &FieldError{Code: CodeBadValue, Field: name, Allowed: []any{true},
					Message: fmt.Sprintf("%s is the fast mode of %s; run %s for the other", m.ID, m.Traits.FastOf, m.Traits.FastOf)}
			}
		case len(vf.Several) > 0:
			// Jobs splits it.
		case f.Part != "":
			parts[f.Part] = w
		default:
			out[f.Param] = f.param(w)
		}
	}
	if len(parts) > 0 {
		size, err := om.size(of, parts, files.Shape)
		if err != nil {
			return nil, err
		}
		out["size"] = size
	}
	for _, f := range om.Fields {
		if _, set := fields[f.Name]; !set || fields[f.Name] == nil || f.Param == "" || len(f.Only) == 0 {
			continue
		}
		if !Applies(of, f.Param, out) {
			return nil, &FieldError{Code: CodeUnsupportedField, Field: f.Name, Message: flagOf(f.Name) + " goes only with " + onlyWords(f.Only)}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		f, _ := om.Field(name)
		w := chosen[name]
		needs := f.Needs[valueText(w)]
		if len(needs) == 0 || Allows(of, f.Param, f.param(w), out) {
			continue
		}
		var allowed []any
		for _, x := range f.Values {
			if Allows(of, f.Param, f.param(x), out) {
				allowed = append(allowed, x)
			}
		}
		return nil, &FieldError{Code: CodeBadValue, Field: name, Allowed: allowed,
			Message: fmt.Sprintf("%s %s needs %s", flagOf(name), valueText(w), onlyWords(needs))}
	}
	// A voice kept at the provider, and a recording or a picture sent as the
	// voice (a ref of a voice model), stand instead of the model's own.
	own := of.Kind == Speech && (files.OwnVoice || files.Roles[RoleRef] > 0)
	if own {
		for _, name := range []string{VoiceParam, SecondVoiceParam} {
			if fields[name] != nil {
				return nil, &FieldError{Code: CodeBadValue, Field: name,
					Message: "a run that clones a voice or speaks with one of yours names no " + flagOf(name) + ": leave it out"}
			}
		}
	}
	for _, f := range om.Fields {
		if !f.Required || fields[f.Name] != nil || (f.Param == VoiceParam && own) {
			continue
		}
		var msg string
		switch {
		case f.Param == VoiceParam && (len(of.InputModalities) == 0 || slices.Contains(of.InputModalities, "text")):
			msg = fmt.Sprintf("%s needs %s: say whose voice reads the text (framy voices %s)", m.ID, flagOf(f.Name), m.ID)
		case f.Param == VoiceParam:
			msg = fmt.Sprintf("%s needs %s: say which target voice to use (framy voices %s)", m.ID, flagOf(f.Name), m.ID)
		case f.Param == LanguageParam:
			msg = fmt.Sprintf("%s needs %s: say the target language, as a BCP 47 tag such as en or es", m.ID, flagOf(f.Name))
		default:
			msg = fmt.Sprintf("%s needs %s", m.ID, flagOf(f.Name))
		}
		if len(f.Values) > 0 && len(f.Values) <= 40 {
			msg += "; one of " + listWords(f.Values)
		}
		return nil, &FieldError{Code: CodeBadValue, Field: f.Name, Allowed: f.Values, Message: msg}
	}
	frames, err := framesOf(of, files.Roles)
	if err != nil {
		return nil, err
	}
	if len(frames) > 0 {
		out[framesParam] = frames
	}
	return out, nil
}

// onlyWords says a condition: "--format gif", "--format png or webp".
func onlyWords(only map[string][]any) string {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(only)) {
		words := make([]string, len(only[name]))
		for i, x := range only[name] {
			words[i] = valueText(x)
		}
		said := strings.Join(words, "")
		if len(words) > 1 {
			said = strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
		}
		parts = append(parts, flagOf(name)+" "+said)
	}
	return strings.Join(parts, " and ")
}

// framesOf names the frames of a run: the start, then the end.
func framesOf(of Offer, roles map[string]int) ([]string, error) {
	start, end := roles[RoleStart], roles[RoleEnd]
	if start == 0 && end == 0 {
		return nil, nil
	}
	p := of.Params[framesParam]
	takes := func(v string) bool { return slices.ContainsFunc(p.Values, func(x any) bool { return x == v }) }
	switch {
	case start > 1 || end > 1:
		return nil, &FieldError{Code: CodeWrongInputs, Message: "one file each for --start and --end"}
	case end > 0 && start == 0:
		return nil, &FieldError{Code: CodeWrongInputs, Field: RoleEnd, Message: "--end needs --start"}
	case !takes(firstFrame):
		return nil, &FieldError{Code: CodeWrongInputs, Field: RoleStart, Message: of.ModelID + " takes no --start"}
	case end > 0 && !takes(lastFrame):
		return nil, &FieldError{Code: CodeWrongInputs, Field: RoleEnd, Message: of.ModelID + " takes no --end"}
	}
	if end > 0 {
		return []string{firstFrame, lastFrame}, nil
	}
	return []string{firstFrame}, nil
}

// The frame types of frame_images.
const (
	firstFrame = "first_frame"
	lastFrame  = "last_frame"
)

// check reads a value the run gave the field: its word as the offer has
// it, or bad_value with the ones it takes.
func (f OfferField) check(val any) (any, error) {
	bad := func(allowed []any, says string) error {
		return &FieldError{Code: CodeBadValue, Field: f.Name, Allowed: allowed, Message: fmt.Sprintf("%s is %s, not %s", f.Name, says, valueText(val))}
	}
	switch f.Type {
	case Enum:
		if w, ok := matchValue(f.Values, val); ok {
			return w, nil
		}
		return nil, bad(f.Values, "one of "+listWords(f.Values))
	case Boolean:
		b, ok := val.(bool)
		if !ok {
			return nil, bad([]any{false, true}, "true or false")
		}
		return b, nil
	case Text:
		s, ok := val.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, bad(nil, "a text")
		}
		return s, nil
	case Range, Integer:
		x, ok := numberOf(val)
		within := fmt.Sprintf("a number from %s to %s", valueText(*f.Min), valueText(*f.Max))
		if f.Type == Integer {
			within = fmt.Sprintf("a whole number from %s to %s", valueText(*f.Min), valueText(*f.Max))
		}
		if !ok || x < *f.Min || x > *f.Max || (f.Type == Integer && x != math.Trunc(x)) {
			err := bad(nil, within).(*FieldError)
			err.Min, err.Max = ptr(*f.Min), ptr(*f.Max)
			return nil, err
		}
		return x, nil
	}
	return nil, bad(nil, "not settable")
}

// numberOf reads a number, or a number written as text.
func numberOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

// matchValue finds v among values: as the same JSON, or as the same text in
// any case, so "1k" is 1K and "8" is 8.
func matchValue(values []any, v any) (any, bool) {
	for _, x := range values {
		if sameValue(x, v) {
			return x, true
		}
	}
	s := valueText(v)
	for _, x := range values {
		if strings.EqualFold(valueText(x), s) {
			return x, true
		}
	}
	return nil, false
}

func valueText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(v)
}

func listWords(values []any) string {
	words := make([]string, len(values))
	for i, v := range values {
		words[i] = valueText(v)
	}
	return strings.Join(words, ", ")
}

// size is the offer's size of the parts a run set: the pair it lists, the
// part left out taken as the default would take it.
func (o OfferFields) size(of Offer, parts map[string]any, shape float64) (any, error) {
	aspect, hasAspect := parts[PartAspect]
	res, hasRes := parts[PartRes]
	def, _ := pairOf(o.sizes, Defaults(of, shape)["size"])
	with := func(keep func(sizePair) bool) []sizePair {
		return slices.DeleteFunc(slices.Clone(o.sizes), func(s sizePair) bool { return !keep(s) })
	}
	var pick []sizePair
	switch {
	case hasAspect && hasRes:
		pick = with(func(s sizePair) bool { return s.aspect == aspect && s.res == res })
		if len(pick) == 0 {
			var allowed []any
			for _, s := range with(func(s sizePair) bool { return s.aspect == aspect }) {
				allowed = append(allowed, s.res)
			}
			return nil, &FieldError{Code: CodeBadValue, Field: "res", Allowed: allowed,
				Message: fmt.Sprintf("with aspect %s, res is one of %s, not %s", aspect, listWords(allowed), res)}
		}
	case hasAspect:
		// The res nearest the default's, as the composer's shapes pick it.
		pick = with(func(s sizePair) bool { return s.aspect == aspect })
		target, _ := resolutionOf(of.Kind, def.res)
		slices.SortStableFunc(pick, func(a, b sizePair) int {
			x, _ := resolutionOf(of.Kind, a.res)
			y, _ := resolutionOf(of.Kind, b.res)
			return nearer(math.Abs(math.Log(x/target)), math.Abs(math.Log(y/target)))
		})
	default:
		pick = with(func(s sizePair) bool { return s.res == res })
		target := shape
		if target <= 0 {
			target, _ = ratioOf(def.aspect)
		}
		slices.SortStableFunc(pick, func(a, b sizePair) int {
			x, _ := ratioOf(a.aspect)
			y, _ := ratioOf(b.aspect)
			return nearer(math.Abs(math.Log(x/target)), math.Abs(math.Log(y/target)))
		})
	}
	return pick[0].value, nil
}

// nearer orders two distances, the one shorter first; ties keep the order.
func nearer(dx, dy float64) int {
	switch {
	case dx < dy-1e-9:
		return -1
	case dy < dx-1e-9:
		return 1
	}
	return 0
}

// FieldsOf turns an offer's settings back into the vocabulary: the field of
// each setting the vocabulary maps, a size as its aspect and res, n as the
// count of one job.
func (v Vocabulary) FieldsOf(m Model, of Offer, settings map[string]any) map[string]any {
	om := v.Map(m, of)
	out := map[string]any{}
	for _, f := range om.Fields {
		vf, _ := v.Field(f.Name)
		switch {
		case vf.FastMode:
			out[f.Name] = m.Traits.FastOf != ""
		case f.Part != "":
			if s, ok := pairOf(om.sizes, settings["size"]); ok {
				out[f.Name] = map[string]string{PartAspect: s.aspect, PartRes: s.res}[f.Part]
			}
		case f.Param == "":
		default:
			x, set := settings[f.Param]
			if !set || x == nil {
				continue
			}
			if w, ok := f.word(x); ok {
				if f.Type == Enum {
					if c, ok := matchValue(f.Values, w); ok {
						w = c
					}
				}
				out[f.Name] = w
			}
		}
	}
	return out
}

// FastOffer is the run of the offer in the model's faster mode: the fast
// model's offer at the same provider. ok is false when the model has no
// fast mode, or not at this provider.
func FastOffer(models []Model, m Model, of Offer) (Model, Offer, bool) {
	if m.Traits.Fast == "" {
		return Model{}, Offer{}, false
	}
	for _, fm := range models {
		if fm.ID != m.Traits.Fast {
			continue
		}
		for _, fo := range fm.Offers {
			if fo.Provider == of.Provider && fo.Hidden == "" {
				return fm, fo, true
			}
		}
	}
	return Model{}, Offer{}, false
}

// Jobs splits count results into the jobs a run of the offer becomes: as
// many as one call makes (AtOnce) in each, the last with the rest, as the
// site's frames go (POST /api/batches). A job of several results sets n.
func Jobs(of Offer, count int) []int {
	if count < 1 {
		return nil
	}
	most := AtOnce(of)
	var out []int
	for count > 0 {
		n := min(count, most)
		out = append(out, n)
		count -= n
	}
	return out
}

// Unmapped lists the parameters of the snapshot's shown offers that the
// vocabulary maps to nothing, for the sync to log: a new parameter shows up
// before an agent needs it. unsendable lists those a field maps that the
// offer cannot send now (OfferFields.Unsendable).
func (v Vocabulary) Unmapped(snap Snapshot) (unmapped, unsendable []string) {
	for _, m := range snap.Models {
		// The agent API runs no voice yet: the fields of a voice come with
		// it (#117).
		if !m.Shown() || m.Kind == Speech {
			continue
		}
		for _, of := range m.Offers {
			if of.Hidden != "" {
				continue
			}
			om := v.Map(m, of)
			for _, p := range om.Unmapped {
				unmapped = append(unmapped, fmt.Sprintf("%s: %s", of.ID, p))
			}
			for _, p := range om.Unsendable {
				unsendable = append(unsendable, fmt.Sprintf("%s: %s", of.ID, p))
			}
		}
	}
	return unmapped, unsendable
}

// Shown reports whether the picker shows the model: it is not hidden, and
// one of its offers is not.
func (m Model) Shown() bool { return shown(m) }
