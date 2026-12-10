// SPDX-License-Identifier: Apache-2.0
package price

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// Billables and units of the price lines framy reads. OpenRouter publishes
// them for image endpoints; the hand-written descriptors use the same form.
const (
	outputImage    = "output_image"
	outputVideo    = "output_video"
	outputText     = "output_text"
	inputImage     = "input_image"
	inputText      = "input_text"
	inputVideo     = "input_video"
	inputReference = "input_reference"
	inputFont      = "input_font"

	// mediaResolution is Gemini's Input detail, how finely it reads the
	// attached pictures and videos.
	mediaResolution = "media_resolution"

	unitImage     = "image"
	unitMegapixel = "megapixel"
	unitToken     = "token"
	unitRequest   = "request"
	unitSecond    = "second"
)

// knownLine reports whether the estimate can read a price line of a model
// of the kind. A voice's lines are its own: the text of a picture is not
// counted as a voice's is, and the other way round.
func knownLine(kind catalog.Kind, billable, unit string) bool {
	if kind == catalog.Speech {
		return speechLine(billable, unit)
	}
	switch billable + "/" + unit {
	case outputImage + "/" + unitImage, outputImage + "/" + unitMegapixel, outputImage + "/" + unitToken, outputImage + "/" + unitRequest,
		inputImage + "/" + unitImage, inputImage + "/" + unitMegapixel, inputImage + "/" + unitToken,
		inputReference + "/" + unitImage, inputReference + "/" + unitRequest,
		inputFont + "/" + unitImage, inputText + "/" + unitToken, outputText + "/" + unitToken,
		inputVideo + "/" + unitToken, outputVideo + "/" + unitToken, inputVideo + "/" + unitSecond:
		return true
	}
	return false
}

// prices reads the lines of an image route or of a direct video offer.
func (c *calc) prices(rows []catalog.Price) {
	type key struct{ billable, unit string }
	groups := map[key][]catalog.Price{}
	var order []key
	for _, p := range rows {
		k := key{p.Billable, p.Unit}
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], p)
	}
	for _, k := range order {
		if _, skip := c.hints.Skip[k.billable]; skip {
			continue
		}
		if !knownLine(c.of.Kind, k.billable, k.unit) {
			c.cannot(k.billable + " per " + k.unit)
			if strings.HasPrefix(k.billable, "output_") {
				c.kind = Unknown
			}
			continue
		}
		chosen, hiRate, ok := c.choose(groups[k])
		if !ok {
			if k.billable == outputImage && k.unit != unitRequest {
				c.outputUnknown("the price of this resolution")
			}
			continue
		}
		// Per-mode fal.ai image price overrides where edit/vectorize/reference
		// endpoints bill a different flat rate than text-to-image.
		if k.billable == outputImage && k.unit == unitImage {
			switch c.of.ID {
			case "fal:bria/fibo-2":
				if len(c.req.Images) > 0 {
					chosen.CostUSD, hiRate = 0.04, 0.04
				}
			case "fal:ideogram/v4.6":
				if len(c.req.Images) > 0 && c.setting("quality") == "high" {
					chosen.CostUSD, hiRate = 0.22, 0.22
				}
			case "fal:ideogram/vector":
				if len(c.req.Images) == 1 && strings.TrimSpace(c.req.Prompt) == "" {
					chosen.CostUSD, hiRate = 0.10, 0.10
				} else if len(c.req.Images) > 0 && c.setting("quality") == "high" {
					chosen.CostUSD, hiRate = 0.32, 0.32
				}
			}
		}
		qLo, qHi, ok := c.quantity(k.billable, k.unit)
		if !ok {
			continue
		}
		c.add(k.billable, chosen.Variant, k.unit, chosen.CostUSD, hiRate, qLo, qHi)
	}
}

// choose picks the line of a group that applies to the request: the most
// specific variant whose parts are all chosen, else the line without a
// variant. hiRate is the dearest line that may apply too.
func (c *calc) choose(rows []catalog.Price) (chosen catalog.Price, hiRate float64, ok bool) {
	var maybe []catalog.Price
	best := -1
	for _, p := range rows {
		if p.Variant == "" {
			if best < 0 {
				chosen, ok = p, true
			}
			continue
		}
		spec, applies, contradicted := c.variant(p.Variant)
		switch {
		case applies && (spec > best || spec == best && p.CostUSD > chosen.CostUSD):
			chosen, ok, best = p, true, spec
		case !applies && !contradicted:
			maybe = append(maybe, p)
		}
	}
	if !ok && len(maybe) > 0 {
		chosen = slices.MinFunc(maybe, func(a, b catalog.Price) int { return cmpFloat(a.CostUSD, b.CostUSD) })
		ok = true
	}
	hiRate = chosen.CostUSD
	for _, p := range maybe {
		hiRate = math.Max(hiRate, p.CostUSD)
	}
	return chosen, hiRate, ok
}

// variant says whether a price variant applies. The overlay's conditions
// come first, a setting nobody chose read as what the provider does without
// it where the catalog says (Param.Default: K3 Edit thinks fast);
// otherwise every part of the name, split at "_", must be a chosen value,
// as low_1k is quality low at resolution 1K. A part that is a value of a
// setting chosen otherwise rules the variant out; a part that matches
// nothing leaves it open.
func (c *calc) variant(name string) (spec int, applies, contradicted bool) {
	if when, ok := c.hints.Variants[name]; ok {
		applies = true
		for param, want := range when {
			p, offered := c.of.Params[param]
			if !offered {
				return 0, false, true
			}
			chosen := c.setting(param)
			if chosen == "" && p.Default != nil {
				chosen = strings.ToLower(toString(p.Default))
			}
			switch {
			case chosen == "":
				applies = false
			case want == catalog.Any:
			case !strings.EqualFold(chosen, strings.ToLower(toString(want))):
				return 0, false, true
			}
		}
		return len(when), applies, false
	}
	parts := strings.Split(strings.ToLower(name), "_")
	applies = true
	for _, part := range parts {
		if c.isChosen(part) {
			continue
		}
		applies = false
		if _, other := c.enumHas(part); other {
			return 0, false, true
		}
	}
	return len(parts), applies, false
}

func (c *calc) isChosen(value string) bool {
	for name := range c.req.Settings {
		if c.setting(name) == value {
			return true
		}
	}
	return false
}

// quantity is how much of a billable the run takes, as a range.
func (c *calc) quantity(billable, unit string) (lo, hi float64, ok bool) {
	if c.of.Kind == catalog.Speech {
		return c.speechQuantity(billable, unit)
	}
	n := c.count()
	refs := float64(len(c.req.Images))
	switch billable + "/" + unit {
	case outputImage + "/" + unitImage:
		// Topaz Upscale Image and Bria Upscale Exact bill per started 24 MP of output.
		if c.of.ID == "fal:topaz/upscale/image/precision" || c.of.ID == "fal:bria/upscale/image/exact" {
			c.about()
			if len(c.req.Images) > 0 && c.req.Images[0].Width > 0 && c.req.Images[0].Height > 0 {
				fLo, fHi := c.factor()
				inPx := float64(c.req.Images[0].Width * c.req.Images[0].Height)
				tLo := math.Max(1, math.Ceil(inPx*fLo*fLo/24_000_000-1e-9))
				tHi := math.Max(1, math.Ceil(inPx*fHi*fHi/24_000_000-1e-9))
				return n * tLo, n * tHi, true
			}
		}
		// A GIF is one picture, the sheet of its frames.
		return n, n, true
	case outputImage + "/" + unitRequest:
		return 1, 1, true
	case outputImage + "/" + unitMegapixel:
		c.about()
		if c.of.ID == "fal:kandinsky/image-sr/v2" && len(c.req.Images) > 0 && c.req.Images[0].Width > 0 && c.req.Images[0].Height > 0 {
			fLo, fHi := c.factor()
			im := c.req.Images[0]
			outMP := func(f float64) float64 {
				w, h := float64(im.Width)*f, float64(im.Height)*f
				if hi := math.Max(w, h); hi > 8192 {
					scale := 8192 / hi
					w *= scale
					h *= scale
				}
				return math.Max(1, math.Ceil(w*h/(1<<20)-1e-9))
			}
			return n * outMP(fLo), n * outMP(fHi), true
		}
		mp := c.outputPixels() / 1e6 * c.sheetCells()
		return n * mp, n * mp, true
	case outputImage + "/" + unitToken:
		lo, hi, ok := c.outputTokens()
		if !ok {
			c.outputUnknown("the tokens of the output image")
			return 0, 0, false
		}
		c.about()
		return n * lo, n * hi, true
	case inputImage + "/" + unitImage, inputReference + "/" + unitImage:
		// fal Seedream 5.5 bills input reference images per output image n.
		if c.of.ID == "fal:bytedance/seedream/v5.5" {
			return refs * n, refs * n, true
		}
		// fal Seedream 5.0 Pro bills each reference after the first, per
		// output image (its model page, 10 December 2026).
		if c.of.ID == "fal:bytedance/seedream/v5/pro/us" {
			extra := max(refs-1, 0)
			return extra * n, extra * n, true
		}
		return refs, refs, true
	case inputReference + "/" + unitRequest:
		if refs > 0 {
			return 1, 1, true
		}
		return 0, 0, true
	case inputImage + "/" + unitMegapixel:
		c.about()
		var mp float64
		for _, im := range c.req.Images {
			mp += float64(im.Width*im.Height) / 1e6
		}
		return mp, mp, true
	case inputImage + "/" + unitToken:
		images := refs + float64(c.req.Frames)
		if images == 0 {
			return 0, 0, true
		}
		if t, ok := c.inputTokensBySize(); ok {
			c.about()
			return t, t, true
		}
		per, ok := c.inputTokens(inputImage)
		if !ok {
			c.cannot("the tokens of the input images")
			return 0, 0, false
		}
		c.about()
		return images * per, images * per, true
	case inputFont + "/" + unitImage:
		// framy sends no font files yet.
		return 0, 0, true
	case inputText + "/" + unitToken:
		// About two runes a token, more than English takes, so the estimate
		// does not come out low for Cyrillic.
		t := math.Ceil(float64(utf8.RuneCountInString(c.req.Prompt)) / 2)
		if t > 0 {
			c.about()
		}
		return t, t, true
	case outputText + "/" + unitToken:
		c.cannot("the text and thinking tokens")
		return 0, 0, false
	case inputVideo + "/" + unitToken:
		if c.req.Video == nil {
			return 0, 0, true
		}
		per, ok := c.inputTokens(inputVideo)
		if !ok {
			c.cannot("the tokens of the input video")
			return 0, 0, false
		}
		c.about()
		t := per * c.videoInSeconds()
		return t, t, true
	case inputVideo + "/" + unitSecond:
		// The seconds of the clip a model edits or extends, as SpaceXSI
		// bills video 1.0's source. It does not say how it counts them, so
		// each clip goes as whole seconds, rounded up, and the price is
		// about.
		if c.req.Video == nil {
			return 0, 0, true
		}
		c.about()
		s := c.videoInSeconds()
		return s, s, true
	case outputVideo + "/" + unitToken:
		// The setting is read lower-case, and the overlay writes 4K as the
		// catalog lists it.
		per, ok := 0, false
		for k, n := range c.hints.Tokens[outputVideo] {
			if strings.EqualFold(k, c.resolution()) {
				per, ok = n, true
			}
		}
		if !ok {
			per, ok = c.hints.Tokens[outputVideo][catalog.Any]
		}
		sLo, sHi, okS := c.seconds()
		if !ok || !okS {
			c.outputUnknown("the tokens of the output video")
			return 0, 0, false
		}
		return float64(per) * sLo, float64(per) * sHi, true
	}
	return 0, 0, false
}

// inputTokens is how many tokens one input image, or one second of an input
// video, takes at the Input detail level chosen (media_resolution), else at
// the provider's default (Any). A level the overlay has no count for takes
// the largest it has, so the estimate does not come out low.
func (c *calc) inputTokens(billable string) (float64, bool) {
	counts := c.hints.Tokens[billable]
	if len(counts) == 0 {
		return 0, false
	}
	if level := c.setting(mediaResolution); level != "" {
		if n, ok := counts[level]; ok {
			return float64(n), true
		}
		return float64(slices.Max(slices.Collect(maps.Values(counts)))), true
	}
	n, ok := counts[catalog.Any]
	return float64(n), ok
}

// videoInSeconds is how long the input videos are together, each rounded
// up to a whole second: Gemini reads a video a frame a second.
func (c *calc) videoInSeconds() float64 {
	clips := c.req.Clips
	if len(clips) == 0 {
		clips = []float64{c.req.Video.Seconds}
	}
	var sum float64
	for _, s := range clips {
		sum += math.Ceil(s - 1e-6)
	}
	return sum
}

// inputTokensBySize counts the input images' tokens from their sizes, when
// the model has a rate per megapixel and every size is known. Frames of a
// video have no size here, so they fall back to the count per image.
func (c *calc) inputTokensBySize() (float64, bool) {
	per, patches := c.hints.InputTokensPerMP, c.hints.OpenAIInputPatches
	if per <= 0 && patches <= 0 || c.req.Frames > 0 {
		return 0, false
	}
	var t float64
	for _, im := range c.req.Images {
		if im.Width <= 0 || im.Height <= 0 {
			return 0, false
		}
		if patches > 0 {
			t += float64(openAIInputTokens(im.Width, im.Height, patches))
		} else {
			t += math.Ceil(float64(im.Width*im.Height) / 1e6 * per)
		}
	}
	return t, true
}

// outputTokens is how many tokens one output image takes: OpenAI's formula,
// or the overlay's count by resolution.
func (c *calc) outputTokens() (lo, hi float64, ok bool) {
	if base := c.hints.OpenAITokens; len(base) > 0 {
		w, h := c.openAISize()
		if f := c.frames(); f > 1 {
			// A GIF is drawn and billed as the sheet of its frames.
			w, h = catalog.GIFSheet(w, h, int(f))
		}
		tokens := func(quality string) float64 {
			t := float64(openAITokens(w, h, base[quality]))
			if f, ok := c.hints.OpenAITokenFactor[quality]; ok {
				// Rounded up: "Math.ceil on the final result matches the
				// API" (OpenAI support on its forum, 29 November 2026). The
				// calculator's Math.round came out a token short at times.
				t = math.Ceil(t*f - 1e-9)
			}
			return t
		}
		if q := c.setting("quality"); q != "" {
			if _, ok := base[q]; !ok {
				return 0, 0, false
			}
			t := tokens(q)
			return t, t, true
		}
		// No quality chosen: anything from the lowest to the highest.
		var ts []float64
		for q := range base {
			ts = append(ts, tokens(q))
		}
		return slices.Min(ts), slices.Max(ts), true
	}
	counts := c.hints.Tokens[outputImage]
	if len(counts) == 0 {
		return 0, 0, false
	}
	res := c.resolution()
	for k, n := range counts {
		if strings.EqualFold(k, res) {
			return float64(n), float64(n), true
		}
	}
	if n, ok := counts[catalog.Any]; ok {
		return float64(n), float64(n), true
	}
	if res == "" {
		var ts []float64
		for _, n := range counts {
			ts = append(ts, float64(n))
		}
		return slices.Min(ts), slices.Max(ts), true
	}
	return 0, 0, false
}

// sheetCells is how many frames' room the sheet of a GIF takes, empty
// cells of its last row included: 9 for 7 frames. 1 for anything else.
func (c *calc) sheetCells() float64 {
	f := int(c.frames())
	if f <= 1 {
		return 1
	}
	w, h := catalog.GIFSheet(1, 1, f)
	return float64(w * h)
}

// outputPixels is the area of one output image: the chosen size, or the
// resolution's square, or a megapixel.
func (c *calc) outputPixels() float64 {
	if w, h, ok := size(c.setting("size")); ok {
		return float64(w * h)
	}
	if s, ok := side(c.resolution()); ok {
		return s * s
	}
	return 1024 * 1024
}

// side is the side of a resolution's square: 1K is 1024, 1.5K 1536, 768 is
// 768.
func side(res string) (float64, bool) {
	if res == "" {
		return 0, false
	}
	k := strings.HasSuffix(res, "k")
	f, err := strconv.ParseFloat(strings.TrimSuffix(res, "k"), 64)
	if err != nil || f <= 0 {
		return 0, false
	}
	if k {
		f *= 1024
	}
	return f, true
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
