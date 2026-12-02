// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"math"
	"slices"
)

// A GIF of GPT Image 2.6 is drawn as one picture: a sheet of its frames,
// ⌈√F⌉ to a row, in as many rows as they fill. OpenAI bills that sheet as it
// would a still of its size, which three measured GIFs match to the cent
// (owner, 1 December 2026, in place of "as many frames, as many pictures"
// of 6 November), and the sheet has the limits of one picture: 655,360 to
// 8,294,400 pixels, at most 3,840 px a side and at most 3:1. Empty cells of
// the last row count: 7 frames make a sheet of 3×3. That the sheet has a
// still's lower limits too is not measured (no measured GIF comes near
// them); a sheet under them is priced outside the range of OpenAI's
// calculator, so it is not offered either.
const (
	GIFSheetMinPixels = 655_360
	GIFSheetMaxPixels = 8_294_400
	GIFSheetMaxSide   = 3840
	GIFSheetMaxRatio  = 3
	// gifFrames is OpenAI's frame_count when none is set.
	gifFrames = 9
)

// GIFSheet is the size of the sheet of frames frames of w×h each.
func GIFSheet(w, h, frames int) (sw, sh int) {
	if frames < 1 {
		frames = 1
	}
	cols := int(math.Ceil(math.Sqrt(float64(frames)) - 1e-9))
	rows := (frames + cols - 1) / cols
	return cols * w, rows * h
}

// GIFFits says whether OpenAI draws a GIF of frames frames of w×h: its sheet
// is within the four limits of one picture.
func GIFFits(w, h, frames int) bool {
	sw, sh := GIFSheet(w, h, frames)
	return sw*sh >= GIFSheetMinPixels && sw*sh <= GIFSheetMaxPixels && sw <= GIFSheetMaxSide && sh <= GIFSheetMaxSide &&
		max(sw, sh) <= GIFSheetMaxRatio*min(sw, sh)
}

// IsGIF says whether the run makes a GIF: its output_format, as set or by
// default, is gif.
func IsGIF(of Offer, settings map[string]any) bool {
	v, set := settings["output_format"]
	if !set || v == nil {
		v = of.Params["output_format"].Default
	}
	return sameValue(v, GIF)
}

// GIFFrames is how many frames a GIF of these settings has: as set, else
// the offer's default, else OpenAI's 9.
func GIFFrames(of Offer, settings map[string]any) int {
	if n, ok := number(settings["frame_count"]); ok && n >= 1 {
		return int(math.Ceil(n))
	}
	if n, ok := number(of.Params["frame_count"].Default); ok && n >= 1 {
		return int(math.Ceil(n))
	}
	return gifFrames
}

// CheckGIF refuses a GIF whose sheet OpenAI would not draw, with what to
// change. Anything else passes.
func CheckGIF(of Offer, settings map[string]any) error {
	if !IsGIF(of, settings) {
		return nil
	}
	v, set := settings["size"]
	if !set || v == nil {
		return nil
	}
	w, h, ok := sizeOf(v)
	if !ok {
		return nil
	}
	frames := GIFFrames(of, settings)
	if GIFFits(int(w), int(h), frames) {
		return nil
	}
	sw, sh := GIFSheet(int(w), int(h), frames)
	return fmt.Errorf("a GIF of %d frames of %v is drawn as one sheet of %dx%d, and OpenAI draws %d to %d pixels, at most %d px a side and %d:1: pick other frames or another number of them",
		frames, v, sw, sh, GIFSheetMinPixels, GIFSheetMaxPixels, GIFSheetMaxSide, GIFSheetMaxRatio)
}

// SizeChoices are the sizes a run of these settings may take: on a GIF the
// offer's GIF frame sizes whose sheet fits its frames, else its sizes.
func SizeChoices(of Offer, settings map[string]any) []any {
	p := of.Params["size"]
	if len(p.GIFValues) == 0 || !IsGIF(of, settings) {
		return p.Values
	}
	frames := GIFFrames(of, settings)
	var out []any
	for _, v := range p.GIFValues {
		if w, h, ok := sizeOf(v); ok && GIFFits(int(w), int(h), frames) {
			out = append(out, v)
		}
	}
	return out
}

// FitGIF keeps a size the run can take as its format and frames change, in
// place: on a GIF, a size that is not among the GIF's frame sizes or whose
// sheet no longer fits steps down to the largest of its shape that fits, or
// of the nearest shape; on a picture, a GIF's frame size goes back to the
// picture size of its shape. The chat calls it after every press; the API
// refuses a GIF that does not fit instead (CheckGIF), so that a size a
// person typed is never changed behind their back.
func FitGIF(of Offer, settings map[string]any) {
	p, ok := of.Params["size"]
	if !ok || len(p.GIFValues) == 0 {
		return
	}
	cur, set := settings["size"]
	if !set || cur == nil {
		return
	}
	in := func(values []any) bool {
		return slices.ContainsFunc(values, func(x any) bool { return sameValue(x, cur) })
	}
	if !IsGIF(of, settings) {
		if !in(p.Values) {
			if v, ok := nearestSize(p.Values, cur, imageSide*imageSide); ok {
				settings["size"] = v
			}
		}
		return
	}
	choices := SizeChoices(of, settings)
	if in(choices) {
		return
	}
	if v, ok := gifSizeFor(choices, cur); ok {
		settings["size"] = v
	}
}

// gifSizeFor is the frame size among choices for a run that asked for
// want: the largest of its shape that is not larger, else the smallest of
// its shape, else the largest of the nearest shape.
func gifSizeFor(choices []any, want any) (any, bool) {
	ww, wh, ok := sizeOf(want)
	if !ok || len(choices) == 0 {
		return nil, false
	}
	r := ww / wh
	var same []any
	for _, v := range choices {
		if w, h, ok := sizeOf(v); ok && math.Abs(w/h-r) < 1e-9 {
			same = append(same, v)
		}
	}
	area := func(v any) float64 { w, h, _ := sizeOf(v); return w * h }
	if len(same) > 0 {
		var best any
		for _, v := range same {
			if area(v) <= ww*wh && (best == nil || area(v) > area(best)) {
				best = v
			}
		}
		if best == nil {
			best = slices.MinFunc(same, func(a, b any) int { return int(area(a) - area(b)) })
		}
		return best, true
	}
	return nearestSize(choices, want, math.Inf(1))
}

// nearestSize is the size among values nearest want's shape and, among
// those, nearest the area given (the largest where area is infinite).
func nearestSize(values []any, want any, area float64) (any, bool) {
	ww, wh, ok := sizeOf(want)
	if !ok {
		return nil, false
	}
	return nearest(values, func(v any) (float64, bool) {
		w, h, ok := sizeOf(v)
		if !ok {
			return 0, false
		}
		d := math.Abs(math.Log(w / h / (ww / wh)))
		if math.IsInf(area, 1) {
			return d - 1e-12*w*h, true
		}
		return d + 0.15*math.Abs(math.Log(w*h/area)), true
	})
}

// checkGIFValues holds a setting's GIFValues to what they are for: frame
// sizes, WxH in multiples of 16 as OpenAI takes them, of a model that makes
// GIFs.
func checkGIFValues(name string, p Param, params map[string]Param) error {
	if len(p.GIFValues) == 0 {
		return nil
	}
	if name != "size" || p.Type != Enum {
		return fmt.Errorf("parameter %s: gif_values are frame sizes, for an enum size only", name)
	}
	if f, ok := params["output_format"]; !ok || !slices.ContainsFunc(f.Values, func(v any) bool { return sameValue(v, GIF) }) {
		return fmt.Errorf("parameter %s: gif_values on a model that makes no GIF", name)
	}
	for _, v := range p.GIFValues {
		w, h, ok := sizeOf(v)
		if !ok || int(w)%16 != 0 || int(h)%16 != 0 || w != math.Trunc(w) || h != math.Trunc(h) {
			return fmt.Errorf("parameter %s: gif value %v is not WxH in multiples of 16", name, v)
		}
	}
	return nil
}
