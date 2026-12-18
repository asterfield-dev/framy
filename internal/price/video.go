// SPDX-License-Identifier: Apache-2.0
package price

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// What a video SKU is billed by. OpenRouter's pricing_skus have no schema;
// the names were read against the prices on the models' pages
// (docs/research/video.md, section 5.3): cents_per_* is in cents, the rest
// in dollars.
type quantity int

const (
	perSecond quantity = iota + 1
	perInputVideoSecond
	perVideoToken
	perMegapixelSecond
	perMegapixelFrame
	perImage
	minimum
)

var unitOf = map[quantity]string{
	perSecond:           "second",
	perInputVideoSecond: "second",
	perVideoToken:       "token",
	perMegapixelSecond:  "megapixel_second",
	perMegapixelFrame:   "megapixel_frame",
	perImage:            unitImage,
	minimum:             "run",
}

// sku is one parsed SKU: what it is billed by, and the settings it is for.
type sku struct {
	name string
	q    quantity
	rate float64
	// refsOnly: a per-image SKU for reference images, not for frames.
	refsOnly bool
	res      string
	audio    string // "yes", "no" or ""
	mode     string
	// long: the rate of a video past a length the name does not give
	// (price.long), as HeyGen's long_duration_seconds_768p.
	long bool
	// open are the parts of the name the parser does not know, such as
	// "precise"; a SKU with any stays a maybe.
	open []string
}

// Modes a SKU can be for, and the phrases that name them.
const (
	modeText       = "text_to_video"
	modeImage      = "image_to_video"
	modeReference  = "reference"
	modeContinue   = "video_continuation"
	modeVideoInput = "with_video_input"
)

var (
	modes      = []string{modeText, modeImage, modeContinue, modeVideoInput, modeReference}
	resolution = regexp.MustCompile(`^\d+(p|k)$`)
	filler     = map[string]bool{"cents": true, "per": true, "duration": true, "seconds": true, "second": true, "output": true, "video": true, "tokens": true, "megapixel": true, "frame": true, "frames": true}
)

var errUnknownSKU = errors.New("unknown SKU")

func parseSKU(name, value string) (sku, error) {
	rate, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return sku{}, fmt.Errorf("SKU %s: %w", name, err)
	}
	parts := strings.Split(name, "_")
	has := func(w ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(w, p) })
	}
	if has("cents") {
		rate /= 100
	}
	s := sku{name: name, rate: rate}
	switch {
	case has("minimum"):
		s.q = minimum
		return s, nil
	case has("megapixel") && has("frame", "frames"):
		s.q = perMegapixelFrame
	case has("megapixel"):
		s.q = perMegapixelSecond
	case has("video") && has("tokens"):
		s.q = perVideoToken
	case has("image", "images") && !has("duration", "second", "seconds"):
		s.q, s.refsOnly = perImage, has("reference")
		return s, nil
	case has("input") && has("video") && has("second", "seconds"):
		s.q = perInputVideoSecond
	case has("second", "seconds"):
		s.q = perSecond
	default:
		return sku{}, fmt.Errorf("%w %s", errUnknownSKU, name)
	}
	rest := "_" + name + "_"
	for _, phrase := range []struct{ text, audio string }{{"_without_audio_", "no"}, {"_with_audio_", "yes"}} {
		if strings.Contains(rest, phrase.text) {
			s.audio = phrase.audio
			rest = strings.Replace(rest, phrase.text, "_", 1)
		}
	}
	for _, m := range modes {
		if strings.Contains(rest, "_"+m+"_") {
			s.mode = m
			rest = strings.Replace(rest, "_"+m+"_", "_", 1)
			break
		}
	}
	for _, p := range strings.Split(strings.Trim(rest, "_"), "_") {
		switch {
		case p == "" || filler[p] || (s.q == perInputVideoSecond && p == "input"):
		case resolution.MatchString(p):
			s.res = p
		case p == "long":
			s.long = true
		default:
			s.open = append(s.open, p)
		}
	}
	return s, nil
}

// quals is what a SKU is for, as a set, so that a SKU for 720p with sound
// can be told to be more specific than one for sound alone.
func (s sku) quals() []string {
	var q []string
	if s.res != "" {
		q = append(q, "res:"+s.res)
	}
	if s.audio != "" {
		q = append(q, "audio:"+s.audio)
	}
	if s.mode != "" {
		q = append(q, "mode:"+s.mode)
	}
	for _, p := range s.open {
		q = append(q, "open:"+p)
	}
	return q
}

// matchSKU says whether a SKU is for the request. A long SKU is for the
// seconds past price.long, which perSecond prices on its own; without the
// hint nothing says when it applies, so it stays a maybe. A SKU that
// price.variants names is for the settings it lists, whatever its name
// says: FLUX Video Upscale's precise and creative rates are its creativity
// 0 and 1.
func (c *calc) matchSKU(s sku) (applies, contradicted bool) {
	applies = len(s.open) == 0 && !s.long
	if _, named := c.hints.Variants[s.name]; named {
		if _, applies, contradicted = c.variant(s.name); contradicted {
			return false, true
		}
	}
	if s.res != "" {
		switch res := c.resolution(); {
		case res == "":
			applies = false
		case res != s.res:
			return false, true
		}
	}
	if s.audio != "" {
		switch a := c.audio(); {
		case a == "":
			applies = false
		case a != s.audio:
			return false, true
		}
	}
	if s.mode != "" && !c.inMode(s.mode) {
		return false, true
	}
	return applies, false
}

// audio is whether the video has sound: the toggle, or on by default where
// the model has one (or has only with-audio SKUs after excluding generate_audio:
// false, as Gemini Omni 1.2 Flash on OpenRouter).
func (c *calc) audio() string {
	switch c.setting("generate_audio") {
	case "true":
		return "yes"
	case "false":
		return "no"
	}
	return "yes"
}

func (c *calc) inMode(mode string) bool {
	r := c.req
	switch mode {
	case modeText:
		return r.Frames == 0 && len(r.Images) == 0 && r.Video == nil
	case modeImage:
		return r.Frames > 0
	case modeReference:
		// HeyGen and Hailuo bill a reference clip or audio at their reference
		// rate, as job 33 of the shared schema showed.
		return len(r.Images) > 0 || c.clipSeconds() > 0 || r.Sounds > 0
	case modeContinue, modeVideoInput:
		return r.Video != nil
	}
	return false
}

// clips are how long the run's reference clips are, on a model that takes
// clips as references rather than as a source to edit. Each is rounded up
// to a hundredth of a second: the provider measures the clip itself, and a
// clip ffprobe reads as 14.948 s was billed as 14.95 s on Wan 3.0 and
// 14.949 s on HeyGen.
func (c *calc) clips() []float64 {
	r := c.m.Traits.References
	if r == nil || r.Video == 0 || c.m.Traits.SourceVideo != nil || c.req.Video == nil {
		return nil
	}
	clips := slices.Clone(c.req.Clips)
	if len(clips) == 0 {
		clips = []float64{c.req.Video.Seconds}
	}
	for i, s := range clips {
		clips[i] = math.Ceil(s*100-1e-6) / 100
	}
	return clips
}

// clipSeconds is how long the run's reference clips are together.
func (c *calc) clipSeconds() float64 {
	var sum float64
	for _, s := range c.clips() {
		sum += s
	}
	return sum
}

// clipFrames is how many frames of reference clips Seedance bills: 24 a
// second, each clip at least price.clip_min_seconds long. Two runs on
// Seedance 2.0 Mini billed a 2 s clip and a 3 s one alike, as 72 frames, so
// one clip no longer than that is exact. A longer clip's 24 frames a second
// come from APIYI's bills, not framy's, and whether the floor holds for each
// of several clips or for all of them is not known: those are about. So is a
// clip beside more than 5 s made: BytePlus's floor grows with the output's
// length (its pricing page, 18 December 2026), and framy knows it only for 4
// and 5 s. A clip the model edits or extends is billed as a reference is.
func (c *calc) clipFrames() float64 {
	clips := c.clips()
	if s := c.inputVideoSeconds(); len(clips) == 0 && s > 0 {
		clips = []float64{s}
		c.about()
	}
	least := c.hints.ClipMinSeconds
	if _, hi, ok := c.seconds(); ok && hi > 5 && len(clips) > 0 {
		c.about()
	}
	if len(clips) > 1 || len(clips) == 1 && (clips[0] <= 0 || clips[0] > least) {
		c.about()
	}
	var frames float64
	for _, s := range clips {
		frames += 24 * math.Max(s, least)
	}
	return frames
}

// skus prices a video route by OpenRouter's SKUs: one SKU per thing billed,
// summed, and at least the minimum where there is one.
func (c *calc) skus(m map[string]string) {
	if len(m) == 0 {
		return
	}
	if c.of.ID == "fal:topaz/upscale/video/precision" {
		c.topazVideo()
		return
	}
	if c.of.ID == "fal:topaz/bit-depth/video" {
		c.topazBitDepth(m)
		return
	}
	if strings.HasPrefix(c.of.ID, "fal:bytedance/seedance-") {
		c.about()
	}
	groups := map[quantity][]sku{}
	for _, name := range slices.Sorted(maps.Keys(m)) {
		s, err := parseSKU(name, m[name])
		if err != nil {
			c.cannot(err.Error())
			c.about()
			continue
		}
		groups[s.q] = append(groups[s.q], s)
	}
	hasInputVideoSKU := len(groups[perInputVideoSecond]) > 0
	for _, q := range []quantity{perSecond, perInputVideoSecond, perVideoToken, perMegapixelSecond, perMegapixelFrame, perImage} {
		rows := groups[q]
		if len(rows) == 0 {
			continue
		}
		var long []sku
		if q == perSecond && c.hints.Long != nil {
			long = slices.DeleteFunc(slices.Clone(rows), func(s sku) bool { return !s.long })
			rows = slices.DeleteFunc(rows, func(s sku) bool { return s.long })
		}
		chosen, hiRate, ok := c.pickSKU(rows)
		if !ok {
			if q != perImage && (q != perInputVideoSecond || c.inputVideoSeconds() > 0) {
				c.outputUnknown("the rate for these settings")
			}
			continue
		}
		qLo, qHi, ok := c.skuQuantity(chosen, hasInputVideoSKU)
		if !ok {
			continue
		}
		if len(long) > 0 && c.pastLong(chosen, hiRate, long, hasInputVideoSKU) {
			continue
		}
		rate, rateHi := chosen.rate, hiRate
		if c.of.ID == "fal:fal-ai/kandinsky6-pro" && q == perSecond {
			// Kandinsky 6.0 Pro scales linearly from 8 steps (~17.8% of 50-step
			// rate) up to 50 steps (100%): 8 steps = $0.24/$0.25, 50 = $1.35/$1.40.
			steps := 50.0
			if s, ok := c.number("num_inference_steps"); ok && s > 0 {
				steps = s
			}
			scale := 0.178 + (steps-8)/42*0.822
			rate *= scale
			rateHi *= scale
			c.about()
		}
		c.add(chosen.name, "", unitOf[q], rate, rateHi, qLo, qHi)
	}
	for _, s := range groups[minimum] {
		if c.lo < s.rate {
			c.lines = append(c.lines, Line{Billable: s.name, Unit: unitOf[minimum], Quantity: 1, RateUSD: s.rate, USD: s.rate - c.lo})
			c.lo = s.rate
		}
		c.hi = math.Max(c.hi, s.rate)
	}
}

// pickSKU takes, of the SKUs that are for the request, the most specific
// one. A SKU at the rate of a broader one it narrows says nothing of its own
// qualifier, and gives way to one that does: Seedance's "without audio" is
// its plain rate, so with a clip attached "with video input" decides, and
// Kling's "text to video at 720p" is its plain rate, so "with audio" does.
// Two left that are specific in different ways give the dearer, and the
// estimate becomes "about".
func (c *calc) pickSKU(rows []sku) (chosen sku, hiRate float64, ok bool) {
	var fits, maybe []sku
	for _, s := range rows {
		switch applies, contradicted := c.matchSKU(s); {
		case applies:
			fits = append(fits, s)
		case !contradicted:
			maybe = append(maybe, s)
		}
	}
	most := slices.DeleteFunc(slices.Clone(fits), func(s sku) bool {
		return slices.ContainsFunc(fits, func(t sku) bool { return narrower(s.quals(), t.quals()) })
	})
	if len(most) > 1 {
		telling := slices.DeleteFunc(slices.Clone(most), func(s sku) bool {
			return slices.ContainsFunc(fits, func(t sku) bool { return narrower(t.quals(), s.quals()) && t.rate == s.rate })
		})
		if len(telling) > 0 {
			most = telling
		}
	}
	if len(most) > 0 {
		chosen = slices.MaxFunc(most, func(a, b sku) int { return cmpFloat(a.rate, b.rate) })
		if slices.ContainsFunc(most, func(s sku) bool { return s.rate != chosen.rate }) {
			c.about()
		}
		ok = true
	} else if len(maybe) > 0 {
		chosen = slices.MinFunc(maybe, func(a, b sku) int { return cmpFloat(a.rate, b.rate) })
		ok = true
	}
	hiRate = chosen.rate
	for _, s := range maybe {
		hiRate = math.Max(hiRate, s.rate)
	}
	return chosen, hiRate, ok
}

// pastLong prices the seconds of a video that may run past price.long's
// length, where the long SKU's rate takes over: HeyGen Video bills a video
// over 15 s at "Video Output (over 15 s)", left out of the discount. It
// reports false when the video cannot be that long, for the caller to price
// it at the plain rate.
//
// Whether the long rate is for the seconds past 15 or for the whole video
// is not known, since no run over 15 s has been made: the likely price
// takes the seconds past it, and the most is the dearer of the two.
func (c *calc) pastLong(plain sku, plainHi float64, rows []sku, hasInputVideoSKU bool) bool {
	after := c.hints.Long.AfterSeconds
	sLo, sHi, ok := c.seconds()
	if !ok || sHi <= after {
		return false
	}
	long, longHi, ok := c.pickSKU(rows)
	if !ok {
		// No long rate for these settings: the plain one, as a guess.
		c.about()
		return false
	}
	// What the provider bills of a listed amount on the long rate.
	kept, keep := 0.0, 1-c.discount
	if c.hints.Long.Undiscounted {
		kept, keep = 1, 1
	}
	clips := 0.0
	if !hasInputVideoSKU {
		clips = c.clipSeconds()
	}
	if clips > 0 {
		c.about()
	}

	// The likely price: the plain rate up to the length, the long one past
	// it, and the reference clips at the plain rate as below 15 s.
	plainQ, longQ := math.Min(sLo, after)+clips, math.Max(0, sLo-after)
	c.lines = append(c.lines, Line{Billable: plain.name, Unit: unitOf[perSecond], Quantity: plainQ, RateUSD: plain.rate, USD: plain.rate * plainQ})
	if longQ > 0 {
		c.lines = append(c.lines, Line{Billable: long.name, Unit: unitOf[perSecond], Quantity: longQ, RateUSD: long.rate, USD: long.rate * longQ})
	}
	c.lo += plain.rate*plainQ + long.rate*longQ
	c.loKept += kept * long.rate * longQ

	// The most: the long rate past the length, or on the whole video.
	split := struct{ plain, long float64 }{plainHi * (after + clips), longHi * (sHi - after)}
	whole := struct{ plain, long float64 }{plainHi * clips, longHi * sHi}
	billed := func(p, l float64) float64 { return p*(1-c.discount) + l*keep }
	if billed(whole.plain, whole.long) > billed(split.plain, split.long) {
		split = whole
	}
	c.hi += split.plain + split.long
	c.hiKept += kept * split.long
	if c.hi > c.lo+1e-9 {
		c.kind = worse(c.kind, UpTo)
	}
	return true
}

// topazVideo prices Topaz Upscale Video on fal.ai: stepped output-height rates
// at 30 fps ($0.40/min 720p, $0.80/min 1080p, $3.10/min 4K for standard models;
// Proteus Natural $0.50/10s at 4K; Gaia 2 $0.10/10s <=1080p, $0.30/10s 4K),
// scaled by target/source FPS / 30 and rounded up once per job to $0.10.
func (c *calc) topazVideo() {
	v := c.req.Video
	if v == nil || v.Seconds <= 0 {
		c.outputUnknown("the source video")
		return
	}
	fLo, fHi := c.factor()
	h := float64(v.Height)
	if h <= 0 {
		h = 720
	}
	fps := 30.0
	if target, ok := c.number("fps"); ok && target > 0 {
		fps = target
	} else if v.FPS > 0 {
		fps = v.FPS
	}
	model := c.setting("enhance_model")
	rateFor := func(outH float64) float64 {
		switch {
		case outH <= 720:
			return 0.40 / 60
		case outH <= 1080:
			if model == "gaia_2" {
				return 0.40 / 60
			}
			return 0.80 / 60
		default:
			switch model {
			case "gaia_2":
				return 1.50 / 60
			case "proteus_natural":
				return 2.60 / 60
			default:
				return 3.10 / 60
			}
		}
	}
	costFor := func(f float64) float64 {
		raw := rateFor(h*f) * v.Seconds * (fps / 30.0)
		return math.Max(0.10, math.Ceil(raw*10-1e-9)/10)
	}
	lo, hi := costFor(fLo), costFor(fHi)
	c.about()
	c.add("topaz_video_upscale", "", "run", lo, hi, 1, 1)
}

// topazBitDepth prices Topaz Bit Depth on fal.ai: a rate a second of the
// clip at 30 fps, by its own size, rounded up once per job to $0.10. fal.ai
// names the prices up to 1080p and at 4K; between them the 4K one is
// counted, and a clip of unknown size is anywhere from one to the other.
func (c *calc) topazBitDepth(skus map[string]string) {
	v := c.req.Video
	if v == nil || v.Seconds <= 0 {
		c.outputUnknown("the source video")
		return
	}
	fps := 30.0
	if v.FPS > 0 {
		fps = v.FPS
	}
	costFor := func(sku string) float64 {
		rate, _ := strconv.ParseFloat(skus[sku], 64)
		return math.Max(0.10, math.Ceil(rate*v.Seconds*fps/30*10-1e-9)/10)
	}
	lo, hi := costFor("duration_seconds_1080p"), costFor("duration_seconds_4k")
	if side := min(v.Width, v.Height); side > 1080 {
		lo = hi
	} else if side > 0 {
		hi = lo
	}
	c.about()
	c.add("topaz_bit_depth", "", "run", lo, hi, 1, 1)
}

// narrower reports whether a is a strict subset of b.
func narrower(a, b []string) bool {
	if len(a) >= len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// inputVideoSeconds is the length of attached video clips billed by an
// input_video_seconds_* SKU (reference clips, or a source video where the
// model takes one instead of references).
func (c *calc) inputVideoSeconds() float64 {
	if s := c.clipSeconds(); s > 0 {
		return s
	}
	if sv := c.m.Traits.SourceVideo; sv != nil && c.req.Video != nil && c.req.Video.Seconds > 0 {
		secs := c.req.Video.Seconds
		if sv.ReadsSeconds > 0 {
			secs = math.Min(secs, sv.ReadsSeconds)
		}
		return math.Ceil(secs*100-1e-6) / 100
	}
	return 0
}

func (c *calc) skuQuantity(s sku, hasInputVideoSKU bool) (lo, hi float64, ok bool) {
	switch s.q {
	case perSecond:
		lo, hi, ok := c.seconds()
		if !ok {
			c.outputUnknown("the length of the video")
			return lo, hi, ok
		}
		// A reference clip's seconds are billed beside the output's, at
		// the same rate: Wan 3.0 and HeyGen through OpenRouter (jobs 47 and
		// 33 of the shared schema, runs of the test bot), and MiniMax for
		// Hailuo 3. When the offer carries its own input_video_seconds_* SKUs
		// (HappyWan on OpenRouter), perInputVideoSecond prices them instead.
		if !hasInputVideoSKU && c.hints.FreeClips == "" {
			if s := c.clipSeconds(); s > 0 {
				c.about()
				lo, hi = lo+s, hi+s
			}
		}
		return lo, hi, true
	case perInputVideoSecond:
		s := c.inputVideoSeconds()
		if s > 0 {
			c.about()
		}
		return s, s, true
	case perVideoToken:
		// Seedance: a token is 1,024 pixels of a frame at the size the
		// model makes, 24 frames a second and one more, rounded down to a
		// whole token. OpenRouter's pages give width × height × 24 ×
		// seconds / 1024, without the extra frame; the bills have it. A
		// reference clip's frames count beside the output's, at the
		// output's size: Seedance 2.0 Mini at 480p 16:9 made 864×496 and
		// billed 4 s with a 2 s clip, and with a 3 s one, as (97 + 72) ×
		// 418.5 = 70,726 tokens (two runs on 31 October).
		sLo, sHi, ok := c.seconds()
		if !ok {
			c.outputUnknown("the length of the video")
			return 0, 0, false
		}
		clip := c.clipFrames()
		w, h, made := c.madeSize()
		if !made {
			// The size OpenRouter lists, which may not be the one made.
			w, h = c.videoSize()
			c.about()
		}
		per := float64(w*h) / 1024
		return math.Floor((24*sLo + 1 + clip) * per), math.Floor((24*sHi + 1 + clip) * per), true
	case perMegapixelSecond:
		// Black Forest Labs bills an upscale by the megapixel-second of the
		// video it delivers, a megapixel being 1,048,576 pixels, at 24 frames
		// a second and pro rata above it. The size it delivers is the
		// source's times the factor, rounded as it rounds it, so this is
		// about.
		v := c.req.Video
		if v == nil {
			c.outputUnknown("the source video")
			return 0, 0, false
		}
		fLo, fHi := c.factor()
		rLo, rHi := frameRate(v)
		mp := float64(v.Width*v.Height) / (1 << 20)
		c.about()
		return mp * fLo * fLo * v.Seconds * rLo, mp * fHi * fHi * v.Seconds * rHi, true
	case perMegapixelFrame:
		// Kandinsky Video SR 2.0 bills per output megapixel-frame at 24 fps
		// (1 + 8*k frames, capped at 361 frames for 15 s).
		v := c.req.Video
		if v == nil || v.Seconds <= 0 {
			c.outputUnknown("the source video")
			return 0, 0, false
		}
		fLo, fHi := c.factor()
		rawFrames := math.Min(361, math.Max(1, math.Round(v.Seconds*24)+1))
		frames := 1 + 8*math.Floor((rawFrames-1)/8)
		w, h := float64(v.Width), float64(v.Height)
		if w <= 0 || h <= 0 {
			w, h = 1280, 720
		}
		mp := w * h / 1e6
		c.about()
		return mp * fLo * fLo * frames, mp * fHi * fHi * frames, true
	case perImage:
		n := float64(len(c.req.Images))
		if !s.refsOnly {
			n += float64(c.req.Frames)
		}
		n = math.Max(0, n-float64(c.hints.FreeImages))
		return n, n, true
	}
	return 0, 0, false
}

// keptFPS is the highest frame rate framy keeps a clip at (internal/media):
// a faster one goes to the provider at this rate.
const keptFPS = 60

// frameRate is how many times the rate at 24 frames a second a video is
// billed: its own frame rate over 24, as framy keeps it, or anything up to
// keptFPS where neither ffprobe nor the browser read one.
func frameRate(v *Video) (lo, hi float64) {
	if v.FPS > 0 {
		r := math.Max(1, math.Min(v.FPS, keptFPS)/24)
		return r, r
	}
	return 1, keptFPS / 24.0
}

// factor is the upscale factor: the chosen one, or the model's range.
func (c *calc) factor() (lo, hi float64) {
	if f, ok := c.number("upscale_factor"); ok && f > 0 {
		return f, f
	}
	if p, ok := c.of.Params["upscale_factor"]; ok && p.Min != nil && p.Max != nil {
		return *p.Min, *p.Max
	}
	return 1, 1
}

// madeSize is the size the overlay says the model makes at the chosen
// resolution and aspect ratio.
func (c *calc) madeSize() (w, h int, ok bool) {
	res, ar := c.resolution(), c.setting("aspect_ratio")
	for r, sizes := range c.hints.Sizes {
		if s, found := sizes[ar]; found && strings.EqualFold(r, res) {
			return size(s)
		}
	}
	return 0, 0, false
}

// videoSize is the output's width and height: the chosen size, else the
// size the model lists for the resolution and the aspect ratio, else the
// resolution's height at that ratio.
func (c *calc) videoSize() (w, h int) {
	if w, h, ok := size(c.setting("size")); ok {
		return w, h
	}
	p := height(c.resolution())
	r, ok := ratio(c.setting("aspect_ratio"))
	if !ok {
		r = 16.0 / 9
	}
	if listed, ok := c.of.Params["size"]; ok && p > 0 {
		var best [2]int
		bestScore := math.Inf(1)
		for _, v := range listed.Values {
			w, h, ok := size(fmt.Sprint(v))
			if !ok || math.Abs(float64(w)/float64(h)/r-1) > 0.03 {
				continue
			}
			// Some models keep the short side, others the area of 16:9.
			score := math.Abs(float64(w*h) - float64(p*p)*16/9)
			if min(w, h) == p {
				score = -1
			}
			if score < bestScore {
				best, bestScore = [2]int{w, h}, score
			}
		}
		if best[0] > 0 {
			return best[0], best[1]
		}
	}
	c.about()
	if p == 0 {
		p = 720
	}
	if r >= 1 {
		return int(math.Round(float64(p) * r)), p
	}
	return p, int(math.Round(float64(p) / r))
}

// height is the short side a video resolution names: 720p is 720, 2K 1440,
// 4K 2160.
func height(res string) int {
	switch res {
	case "1k":
		return 1080
	case "2k":
		return 1440
	case "4k":
		return 2160
	}
	n, err := strconv.Atoi(strings.TrimSuffix(res, "p"))
	if err != nil {
		return 0
	}
	return n
}
