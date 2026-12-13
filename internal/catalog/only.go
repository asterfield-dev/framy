// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"maps"
	"slices"
)

// checkOnly holds a setting's Only to the offer it is in: every setting it
// names is an enum of the offer, with the values listed among its own, and
// none of them goes only with another.
func checkOnly(name string, p Param, params map[string]Param) error {
	for other, values := range p.Only {
		q, ok := params[other]
		switch {
		case other == name:
			return fmt.Errorf("parameter %s: only names itself", name)
		case !ok:
			return fmt.Errorf("parameter %s: only names %s, which the model does not list", name, other)
		case q.Type != Enum:
			return fmt.Errorf("parameter %s: only names %s, which is not an enum", name, other)
		case len(q.Only) > 0:
			return fmt.Errorf("parameter %s: only names %s, which goes only with another setting itself", name, other)
		case len(values) == 0:
			return fmt.Errorf("parameter %s: only lists no value of %s", name, other)
		}
		for _, v := range values {
			if !slices.ContainsFunc(q.Values, func(x any) bool { return sameValue(x, v) }) {
				return fmt.Errorf("parameter %s: only lists %v, which is not a value of %s", name, v, other)
			}
		}
	}
	return nil
}

// checkNeeds holds a setting's Needs to the offer it is in: the setting is
// an enum, each key one of its values, and every setting named an enum or a
// range of the offer, other than itself, with the values listed among its own.
func checkNeeds(name string, p Param, params map[string]Param) error {
	if len(p.Needs) > 0 && p.Type != Enum {
		return fmt.Errorf("parameter %s: needs is an enum's", name)
	}
	for value, needs := range p.Needs {
		if !slices.ContainsFunc(p.Values, func(x any) bool { return valueText(x) == value }) {
			return fmt.Errorf("parameter %s: needs names %s, which is not one of its values", name, value)
		}
		for other, values := range needs {
			q, ok := params[other]
			switch {
			case other == name:
				return fmt.Errorf("parameter %s: needs names itself", name)
			case !ok:
				return fmt.Errorf("parameter %s: needs names %s, which the model does not list", name, other)
			case q.Type != Enum && q.Type != Range:
				return fmt.Errorf("parameter %s: needs names %s, which is not an enum or a range", name, other)
			case len(values) == 0:
				return fmt.Errorf("parameter %s: needs lists no value of %s", name, other)
			}
			for _, v := range values {
				if !has(q, v) {
					return fmt.Errorf("parameter %s: needs lists %v, which is not a value of %s", name, v, other)
				}
			}
		}
	}
	return nil
}

// has tells whether v is one of an enum's values, or a number within a range.
func has(p Param, v any) bool {
	if p.Type == Range {
		f, ok := number(v)
		return ok && (p.Min == nil || f >= *p.Min) && (p.Max == nil || f <= *p.Max)
	}
	return slices.ContainsFunc(p.Values, func(x any) bool { return sameValue(x, v) })
}

// Allows tells whether the value v of the offer's setting name goes with
// these settings: every setting its Needs names for v has one of the values
// listed, as set, else as its default. A value Needs does not name goes
// with anything.
func Allows(of Offer, name string, v any, settings map[string]any) bool {
	for other, values := range of.Params[name].Needs[valueText(v)] {
		x, set := settings[other]
		if !set || x == nil {
			x, set = defaultOf(of.Kind, other, of.Params[other], 0)
		}
		if !set || !slices.ContainsFunc(values, func(y any) bool { return sameValue(y, x) }) {
			return false
		}
	}
	return true
}

// Applies tells whether the offer's setting name goes with these settings:
// the offer lists it, and every setting its Only names has one of the values
// listed, as set, else as its default. frame_count goes with
// output_format gif, never with a PNG.
func Applies(of Offer, name string, settings map[string]any) bool {
	p, ok := of.Params[name]
	if !ok {
		return false
	}
	for other, values := range p.Only {
		v, set := settings[other]
		if !set || v == nil {
			v, set = defaultOf(of.Kind, other, of.Params[other], 0)
		}
		if !set || !slices.ContainsFunc(values, func(x any) bool { return sameValue(x, v) }) {
			return false
		}
	}
	return true
}

// Fill completes the settings of a run on a person's key, in place: every
// setting it left out takes its default (Defaults), a setting that goes only
// with another (Param.Only) takes its default once that one has a value it
// goes with, and is dropped while it has not. A GIF gets OpenAI's 9 frames
// of 200 ms when none were chosen, and a PNG goes without them, so what is
// priced is what is sent.
func Fill(of Offer, settings map[string]any, shape float64) {
	for name, v := range defaults(of, shape, settings) {
		if cur, set := settings[name]; !set || cur == nil {
			settings[name] = v
		}
	}
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if p, ok := of.Params[name]; ok && len(p.Only) > 0 && !Applies(of, name, settings) {
			delete(settings, name)
		}
	}
}
