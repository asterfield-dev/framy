// SPDX-License-Identifier: Apache-2.0

// Package catalog keeps the models framy can run and the offers they come in.
// Three sources feed it: what OpenRouter publishes, what catalog/openai.yaml,
// catalog/gemini.yaml, catalog/xai.yaml, catalog/alibaba.yaml and
// catalog/elevenlabs.yaml describe by hand in the same form,
// and what catalog/overlay.yaml adds on top, which no API says. Build turns them into
// one Snapshot; the store saves it and disables what left.
package catalog

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type Kind string

const (
	Image Kind = "image"
	Video Kind = "video"
	// Speech is a voice read from a text (docs/design.md, Voice). It runs
	// on the site, the Mini App and the CLI; the Telegram bot and chats
	// never offer it (OfKinds).
	Speech Kind = "speech"
)

func (k Kind) valid() bool { return k == Image || k == Video || k == Speech }

// OfKinds keeps the models of the given kinds, for a surface that runs only
// those: the bot and the chats run images and videos and never a voice.
func OfKinds(models []Model, kinds ...Kind) []Model {
	out := make([]Model, 0, len(models))
	for _, m := range models {
		if slices.Contains(kinds, m.Kind) {
			out = append(out, m)
		}
	}
	return out
}

// Providers a person can connect. An offer's id is "<provider>:<model id>".
const (
	OpenRouter = "openrouter"
	OpenAI     = "openai"
	Gemini     = "gemini"
	// XAI is SpaceXSI's API (api.x.ai), xAI before its renames; the code
	// and the logs keep the API's old name.
	XAI = "xai"
	// Alibaba is Alibaba Cloud Model Studio's Token Plan
	// (token-plan.<region>.maas.aliyuncs.com).
	Alibaba = "alibaba"
	// ElevenLabs is ElevenLabs' API (api.elevenlabs.io and its data
	// residency hosts).
	ElevenLabs = "elevenlabs"
	// Fal is fal.ai (api.fal.ai and queue.fal.run), an aggregator: it runs
	// other makers' models, so it names no maker of its own (makers).
	Fal = "fal"
)

// ProviderName is how people see a provider: on the site, in the bot and in
// the chat, the same in every language. Google's is AI Studio, where its key
// is made and its billing is turned on; the code and the logs call it Gemini.
// The site keeps the same names in internal/web/app/src/catalog.js (PNAME).
func ProviderName(provider string) string {
	switch provider {
	case OpenRouter:
		return "OpenRouter"
	case OpenAI:
		return "OpenAI"
	case Gemini:
		return "AI Studio"
	case XAI:
		return "SpaceXSI"
	case Alibaba:
		return "Alibaba Token Plan"
	case ElevenLabs:
		return "ElevenLabs"
	case Fal:
		return "fal.ai"
	}
	return provider
}

// NeedsImageVideo reports whether running an offer of provider and kind
// requires a plan-gated image/video capability on the person's connection
// (ElevenLabs Flows Image & Video API requires a Pro plan or above and the
// Image & Video / Flows scope on the key).
func NeedsImageVideo(provider string, kind Kind) bool {
	return provider == ElevenLabs && (kind == Image || kind == Video)
}

// makers names the company behind a direct provider's models, for a model
// OpenRouter does not carry and the overlay does not name. fal.ai is not
// here: it hosts other makers' models, so a model only fal.ai carries takes
// its maker from the overlay.
var makers = map[string]string{OpenAI: "OpenAI", Gemini: "Google", XAI: "SpaceXSI", Alibaba: "Alibaba", ElevenLabs: "ElevenLabs"}

// OfferID is the offer's key in the catalog and in jobs.
func OfferID(provider, providerModelID string) string {
	return provider + ":" + providerModelID
}

// Param is one setting of a model, in OpenRouter's form: an enum of values, a
// range or a boolean. The composer draws a control from it, and a parameter a
// model does not list is not drawn at all.
type Param struct {
	Type   string   `json:"type" yaml:"type"`
	Values []any    `json:"values,omitempty" yaml:"values,omitempty"`
	Min    *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max    *float64 `json:"max,omitempty" yaml:"max,omitempty"`
	// Default is what the provider does when the field is left out, where a
	// hand-written descriptor says so. A setting that no rule of Defaults
	// decides starts on it, so a run nobody set it for is no worse than the
	// provider's own. It is one of Values, or within a range.
	Default any `json:"default,omitempty" yaml:"default,omitempty"`
	// Only, where a hand-written descriptor says so, is when the setting
	// goes at all: while every setting it names has one of the values
	// listed, as set or as its default. GPT Image 2.6's frame_count goes
	// only with output_format gif. A setting it leaves out gets no default
	// and is not sent (Applies, Fill).
	Only map[string][]any `json:"only,omitempty" yaml:"only,omitempty"`
	// GIFValues, where a hand-written descriptor gives them, are an enum's
	// values while output_format is gif: GPT Image 2.6's frame sizes,
	// smaller than any picture's, since a GIF is drawn as one sheet of its
	// frames with the limits of one picture (GIFSheet). SizeChoices keeps
	// those whose sheet fits the frames.
	GIFValues []any `json:"gif_values,omitempty" yaml:"gif_values,omitempty"`
	// Needs, where a hand-written descriptor says so, is when one value of
	// the setting goes: while every setting it names has one of the values
	// listed, as set or as its default. GPT Image's background transparent
	// needs output_format png or webp. A key is the value as text (Allows).
	Needs map[string]map[string][]any `json:"needs,omitempty" yaml:"needs,omitempty"`
	// Passthrough marks a setting the provider takes among its own options
	// rather than as a field of the request. The overlay supplies its values,
	// since OpenRouter lists only the names.
	Passthrough bool `json:"passthrough,omitempty" yaml:"-"`
	// Refused are the values a text setting does not take, as the overlay
	// excludes them: a free-text voice id of Seed Audio named after a real
	// actor (Seed-TTS lists the same ids, and the overlay leaves them out of
	// its enum). A value matches whatever its case and the spaces around it
	// (RefusedText).
	Refused []any `json:"refused,omitempty" yaml:"-"`
	// Required, where a hand-written descriptor says so, is a setting a run
	// cannot go without and that has no default to fall back on: Gemini's
	// voice, since Gemini has no voice of its own to speak with. A run that
	// leaves it out is refused when it is created, never in the worker.
	Required bool `json:"required,omitempty" yaml:"required,omitempty"`
}

// Parameter types. Text exists only for pass-through settings such as a
// negative prompt.
const (
	Enum    = "enum"
	Range   = "range"
	Boolean = "boolean"
	Text    = "text"
)

func (p Param) validate(name string, allowText bool) error {
	if p.Required && p.Default != nil {
		return fmt.Errorf("parameter %s: a required setting has no default", name)
	}
	switch p.Type {
	case Enum:
		if len(p.Values) == 0 {
			return fmt.Errorf("parameter %s: an enum needs values", name)
		}
		if p.Default != nil && !slices.ContainsFunc(p.Values, func(v any) bool { return sameValue(v, p.Default) }) {
			return fmt.Errorf("parameter %s: the default %v is not one of the values", name, p.Default)
		}
	case Range:
		if p.Min == nil || p.Max == nil || *p.Min > *p.Max {
			return fmt.Errorf("parameter %s: a range needs min <= max", name)
		}
		if p.Default != nil {
			if d, ok := number(p.Default); !ok || d < *p.Min || d > *p.Max {
				return fmt.Errorf("parameter %s: the default %v is not within %v to %v", name, p.Default, *p.Min, *p.Max)
			}
		}
	case Boolean:
	case Text:
		if !allowText {
			return fmt.Errorf("parameter %s: text is only for pass-through settings", name)
		}
	default:
		return fmt.Errorf("parameter %s: unknown type %q", name, p.Type)
	}
	return nil
}

// RefusedText is the first setting among settings whose text value the
// offer, or one of its routes, refuses (Param.Refused), and that value; ""
// when none is.
func RefusedText(of Offer, settings map[string]any) (string, string) {
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		s, ok := settings[name].(string)
		if !ok {
			continue
		}
		for _, params := range allParams(&of) {
			if p, ok := params[name]; ok && p.Type == Text && p.refuses(s) {
				return name, s
			}
		}
	}
	return "", ""
}

func (p Param) refuses(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return slices.ContainsFunc(p.Refused, func(x any) bool {
		v, ok := x.(string)
		return ok && strings.ToLower(strings.TrimSpace(v)) == s
	})
}

// without returns p with the given enum values removed. Values compare as
// their JSON, so 4 from YAML equals 4 from JSON.
func (p Param) without(drop []any) Param {
	if p.Type != Enum {
		return p
	}
	out := p
	out.Values = nil
	for _, v := range p.Values {
		if !slices.ContainsFunc(drop, func(d any) bool { return sameValue(d, v) }) {
			out.Values = append(out.Values, v)
		}
	}
	return out
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		switch y := b.(type) {
		case float64:
			return x == y
		case int:
			return x == float64(y)
		}
	case int:
		switch y := b.(type) {
		case int:
			return x == y
		case float64:
			return float64(x) == y
		}
	case nil:
		return b == nil
	}
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

// Price is one billable line of a route, as OpenRouter publishes it for image
// endpoints: what is billed, per which unit, at what cost, and for which
// variant (a resolution tier, a surcharge).
type Price struct {
	Billable string  `json:"billable" yaml:"billable"`
	Unit     string  `json:"unit" yaml:"unit"`
	CostUSD  float64 `json:"cost_usd" yaml:"cost_usd"`
	Variant  string  `json:"variant,omitempty" yaml:"variant,omitempty"`
}

// DatedPrice is a line of a hand-written offer's rates with the day it is
// billed from: the descriptor's own line has none, and a dated value of it
// has the day the provider changes the rate (catalog/gemini.yaml: Google
// doubles Gemini 3.8 TTS on 1 January 2027).
type DatedPrice struct {
	// From is the first day of the rate, YYYY-MM-DD, from midnight UTC;
	// empty for the line the descriptor starts with.
	From string `json:"from,omitempty"`
	Price
}

// fromTime is the moment the line is billed from, zero for the first one
// and for a day that does not parse (pricesDuring counts such a line toward
// the dearest on its own).
func (d DatedPrice) fromTime() time.Time {
	t, err := time.Parse(time.DateOnly, d.From)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Route is a place an offer's request can go. OpenRouter routes an image model
// to one of several upstream providers, each with its own parameters and
// price; a video model and a direct provider have one route.
type Route struct {
	// Provider is OpenRouter's slug of the upstream, such as
	// "google-ai-studio"; empty for a direct provider and for video.
	Provider string `json:"provider,omitempty"`
	// Upstream is the tag of a video model's one upstream at OpenRouter,
	// such as "google-vertex": the key its own options go under
	// (provider.options.<tag>). Empty when it has several or they were not
	// read, and for an image route, whose Provider is that key.
	Upstream    string           `json:"upstream,omitempty"`
	Params      map[string]Param `json:"params,omitempty"`
	Passthrough []string         `json:"passthrough,omitempty"`
	Prices      []Price          `json:"prices,omitempty"`
	// Schedule is every line of a hand-written offer whose rates change on
	// a day, each value with the day it is billed from, in order; empty for
	// any other route. Prices are then the rates in force when the snapshot
	// was built, and PricedAt and PricedDuring read the schedule, so a run
	// is priced at the rate of its own time, also between midnight and the
	// next sync.
	Schedule []DatedPrice `json:"schedule,omitempty"`
	// SKUs is OpenRouter's pricing_skus of a video model, kept as published:
	// the units are not documented, and the estimate reads them.
	SKUs map[string]string `json:"skus,omitempty"`
	// Discount is the share OpenRouter takes off the listed rates on this
	// route, 0.15 for 15%: the rates above stay as listed, and the estimate
	// takes it off their total.
	Discount float64 `json:"discount,omitempty"`
	// DiscountUntil is the first day, YYYY-MM-DD from midnight UTC, the
	// Discount no longer holds: a hand-written offer's promotion with an
	// end the provider announced (catalog/fal.yaml: fal.ai's 50% off Muse
	// Video 2 until 1 January 2027). PricedDuring drops the Discount for a
	// run that may reach that day, so an estimate never comes out low.
	// Empty for a discount OpenRouter reports, which each sync reads anew.
	DiscountUntil string `json:"discount_until,omitempty"`
	// Free is the same model on the same upstream at no price, where
	// OpenRouter lists one: its ":free" id. A run it can take goes there.
	Free *FreeVariant `json:"free,omitempty"`
	// Pinned: the overlay's upstreams narrowed this OpenRouter offer to a
	// subset of upstreams, so the adapter still pins provider.only even when
	// every remaining route takes the request.
	Pinned bool `json:"pinned,omitempty"`
	// TextLimit is the offer's own character limit on a voice text, where a
	// hand-written descriptor caps it below the model's (fal HeyGen Voice 1
	// and Eleven v4 Turbo cap text at 5,000 characters).
	TextLimit int `json:"text_limit,omitempty"`
}

// FreeVariant is an image or a voice model's ":free" id at OpenRouter: the
// same model, served by the same upstream, at a price of zero and under
// OpenRouter's limits on free models, counted per account (docs/design.md,
// Who pays). An image's is not on the Images API, so it runs through chat
// completions, and it takes one image a request. A model OpenRouter lists
// only as its free id has a variant on every route and no price
// (Upstream.FreeOnly).
type FreeVariant struct {
	// Model is the id to send, such as "recraft/recraft-v4.1-flash-v2:free".
	Model string `json:"model"`
	// Inputs are what it takes besides the prompt, as OpenRouter's
	// input_modalities: "image" when it edits photos.
	Inputs []string `json:"inputs,omitempty"`
	// Until is OpenRouter's expiration_date, YYYY-MM-DD: from that day the
	// id is gone. Empty when OpenRouter gave none.
	Until string `json:"until,omitempty"`
	// Voices are the voices the free variant speaks, where OpenRouter lists
	// them on /models (heygen/heygen-voice-1-turbo:free lists 10 of the 24
	// voices of its paid model). Empty when none are listed.
	Voices []string `json:"voices,omitempty"`
}

// TakesVoice reports whether the free variant speaks with voice: any voice
// when it publishes no list of its own or none was asked, else a listed one.
func (f *FreeVariant) TakesVoice(voice string) bool {
	if f == nil || len(f.Voices) == 0 || voice == "" {
		return true
	}
	return slices.Contains(f.Voices, voice)
}

// Live reports whether the variant still runs at now.
func (f *FreeVariant) Live(now time.Time) bool {
	if f == nil || f.Model == "" {
		return false
	}
	if f.Until == "" {
		return true
	}
	until, err := time.Parse(time.DateOnly, f.Until)
	return err == nil && now.Before(until)
}

// Takes reports whether a run with this many images among its files, and
// this many results, can go to the variant: one result, and photos only
// when it takes them.
func (f *FreeVariant) Takes(images, results int) bool {
	if results > 1 {
		return false
	}
	return images == 0 || slices.Contains(f.Inputs, "image")
}

// FreeRoute is the route whose free variant takes a run of this many images
// and results at now, if one does.
func (of Offer) FreeRoute(now time.Time, images, results int) (Route, bool) {
	for _, r := range of.Routes {
		if r.Free.Live(now) && r.Free.Takes(images, results) {
			return r, true
		}
	}
	return Route{}, false
}

// PricedAt is the offer with each route's prices those in force at t.
func (of Offer) PricedAt(t time.Time) Offer { return of.PricedDuring(t, t) }

// PricedDuring is the offer with, on each line of a route, the dearest rate
// in force at any moment from a to b: a run is billed by the provider at
// the moment its request arrives, which framy knows only to lie between
// the two, so a change of rate in between never makes its cost come out
// low. A discount that ends by b is dropped for the same reason. An offer
// without a schedule or a dated discount is returned as it is.
func (of Offer) PricedDuring(a, b time.Time) Offer {
	if !slices.ContainsFunc(of.Routes, func(r Route) bool { return len(r.Schedule) > 0 || r.DiscountUntil != "" }) {
		return of
	}
	if b.Before(a) {
		a, b = b, a
	}
	of.Routes = slices.Clone(of.Routes)
	for i, r := range of.Routes {
		if len(r.Schedule) > 0 {
			of.Routes[i].Prices = pricesDuring(r.Schedule, a, b)
		}
		if r.DiscountUntil != "" && !discountHolds(r.DiscountUntil, b) {
			of.Routes[i].Discount = 0
		}
	}
	return of
}

// discountHolds reports whether a discount that ends on the day until still
// holds at t. A day that does not parse (only a row saved by hand could
// hold one) ends it.
func discountHolds(until string, t time.Time) bool {
	end, err := time.Parse(time.DateOnly, until)
	return err == nil && t.Before(end)
}

// pricesDuring reads a schedule: for each line, in the order the lines
// first appear, the dearest of the value in force at a and of every value
// that starts after a and by b.
func pricesDuring(schedule []DatedPrice, a, b time.Time) []Price {
	type line struct{ billable, unit, variant string }
	var order []line
	at := map[line]DatedPrice{}
	dearest := map[line]float64{}
	for _, d := range schedule {
		k := line{d.Billable, d.Unit, d.Variant}
		cur, seen := at[k]
		if !seen {
			order = append(order, k)
		}
		if _, err := time.Parse(time.DateOnly, d.From); d.From != "" && err != nil {
			// A day that does not parse (only a row saved by hand could
			// hold one) counts toward the dearest whatever its place.
			dearest[k] = max(dearest[k], d.CostUSD)
			continue
		}
		from := d.fromTime()
		switch {
		case !from.After(a):
			// In force at a, unless a later value already is.
			if !seen || !cur.fromTime().After(from) {
				at[k] = d
			}
		case !from.After(b):
			dearest[k] = max(dearest[k], d.CostUSD)
		}
	}
	out := make([]Price, 0, len(order))
	for _, k := range order {
		// Every line starts undated (the descriptor's check), so a value is
		// in force at a.
		out = append(out, Price{Billable: k.billable, Unit: k.unit, Variant: k.variant, CostUSD: max(dearest[k], at[k].CostUSD)})
	}
	return out
}

// Discounted reports whether d is a discount framy believes: above zero and
// below one. Anything else is no discount, so a broken answer never makes a
// run look free.
func Discounted(d float64) bool { return d > 0 && d < 1 }

func (r Route) accepts(passthrough string) bool {
	return slices.Contains(r.Passthrough, passthrough)
}

// Offer is a model at one provider.
type Offer struct {
	ID              string
	ModelID         string
	Provider        string
	ProviderModelID string
	Kind            Kind
	// Name and Description are the source's own, before the overlay.
	Name            string
	Description     string
	InputModalities []string
	Params          map[string]Param
	Routes          []Route
	// ExpiresOn is the day OpenRouter says the model leaves, if it said so.
	ExpiresOn *time.Time
	// Hidden says why the picker leaves the offer out; empty while shown.
	Hidden string
	// Created is when OpenRouter listed the model, zero for a hand-written
	// offer. It is not saved: Build reads it to settle a short id two models
	// would share, and keeps the outcome in the model's traits.
	Created time.Time
}

// Effort is the one "Effort" control framy shows for whatever the model calls
// it, with the values in order from least to most.
type Effort struct {
	Parameter string   `json:"parameter" yaml:"parameter"`
	Values    []string `json:"values" yaml:"values"`
}

// References is how many inputs of each kind a model takes besides its
// frames, and how long and how large an attached video or sound may be. For
// a video model OpenRouter publishes no numbers; for an image model Image
// lowers the count OpenRouter lists, where the maker takes fewer.
type References struct {
	Image int `json:"image,omitempty" yaml:"image,omitempty"`
	Video int `json:"video,omitempty" yaml:"video,omitempty"`
	Audio int `json:"audio,omitempty" yaml:"audio,omitempty"`
	// Files is the most files of all kinds together, where the maker caps
	// them below the sum. FilesMin is the least files of all kinds together,
	// for a model that takes one of several kinds (Dubbing: an audio or a video).
	Files    int `json:"files,omitempty" yaml:"files,omitempty"`
	FilesMin int `json:"files_min,omitempty" yaml:"files_min,omitempty"`
	// VideoClip and AudioClip bound the attached videos and sounds.
	VideoClip *Clip `json:"video_clip,omitempty" yaml:"video_clip,omitempty"`
	AudioClip *Clip `json:"audio_clip,omitempty" yaml:"audio_clip,omitempty"`
	// VideoMB is the size of a clip a provider takes, in the makers'
	// megabytes, where it is less than VideoClip's: fal.ai sends Nano
	// Banana a clip inside the request, 15 MB at most.
	VideoMB map[string]int `json:"video_mb,omitempty" yaml:"video_mb,omitempty"`
	// FrameRequired: a video model that makes a video only from a start
	// frame, so a run needs a picture. OpenRouter's frame_images says only
	// that one is taken.
	FrameRequired bool `json:"frame_required,omitempty" yaml:"frame_required,omitempty"`
	// ImageRequired: the model needs at least one reference image (lip-sync).
	ImageRequired bool `json:"image_required,omitempty" yaml:"image_required,omitempty"`
	// AudioRequired: the model needs at least one sound (voice changer,
	// voice isolator, lip-sync). AudioSource marks that sound as the source
	// being transformed rather than a style reference.
	AudioRequired bool `json:"audio_required,omitempty" yaml:"audio_required,omitempty"`
	AudioSource   bool `json:"audio_source,omitempty" yaml:"audio_source,omitempty"`
	// ImageDurations are the only lengths, in seconds, of a video made from
	// reference images, where the maker makes those at fewer lengths than
	// from words or frames: Veo 3.1 at 8 s only.
	ImageDurations []float64 `json:"image_durations,omitempty" yaml:"image_durations,omitempty"`
	// FrameDurations are the only lengths of a video made from frames, where
	// the maker makes those at fewer lengths than from words: Gemini Omni 1.2
	// at 3 to 10 s, where words go to 15.
	FrameDurations []float64 `json:"frame_durations,omitempty" yaml:"frame_durations,omitempty"`
	// Of a voice model (docs/design.md, Voice): ImageNeedsAudio, a picture
	// goes only beside a sound, as HeyGen Voice's scene image sets the room
	// a cloned voice speaks in; ImageAlone, a picture goes only without
	// sounds, as Seed Audio designs a voice from a picture alone.
	ImageNeedsAudio bool `json:"image_needs_audio,omitempty" yaml:"image_needs_audio,omitempty"`
	ImageAlone      bool `json:"image_alone,omitempty" yaml:"image_alone,omitempty"`
	// AudioNeedsVisual: a reference sound goes only beside a reference
	// picture or clip, as PixVerse V7 makes a video from references only
	// when one of them is something to see.
	AudioNeedsVisual bool `json:"audio_needs_visual,omitempty" yaml:"audio_needs_visual,omitempty"`
	// Experimental: OpenRouter lists the references, and no run has shown
	// that the upstream takes them, as Qwen3-TTS on Together (2 December
	// 2026). The picker says so.
	Experimental bool `json:"experimental,omitempty" yaml:"experimental,omitempty"`
}

// Clip bounds the attached videos or sounds of one run: the seconds and the
// size of each, and the seconds of all of them together.
type Clip struct {
	MinSeconds   float64 `json:"min_seconds,omitempty" yaml:"min_seconds,omitempty"`
	MaxSeconds   float64 `json:"max_seconds,omitempty" yaml:"max_seconds,omitempty"`
	TotalSeconds float64 `json:"total_seconds,omitempty" yaml:"total_seconds,omitempty"`
	// MaxMB is in the makers' megabytes, a million bytes each.
	MaxMB int `json:"max_mb,omitempty" yaml:"max_mb,omitempty"`
}

// Deprecation is a maker's word that a model goes away.
type Deprecation struct {
	// ShutsDown is the day it stops, as YYYY-MM-DD, when the maker gave
	// one; OpenRouter's leaving day when every offer has one.
	ShutsDown string `json:"shuts_down,omitempty" yaml:"shuts_down,omitempty"`
	// Successor is the model the maker names in its place.
	Successor string `json:"successor,omitempty" yaml:"successor,omitempty"`
}

// Face policies of a model towards photos of real people.
const (
	// FacesRejected: a photo with a real person's face is refused.
	FacesRejected = "rejected"
	// FacesAdults: adults are accepted, children are not.
	FacesAdults = "adults"
)

// SourceVideo is what a model needs from an attached video: an uploaded one,
// or a finished result through "Edit". Any model whose offer takes video
// input works on one; this says more only where a source does.
type SourceVideo struct {
	// Required: the model runs only on an attached video, as editors and
	// upscalers do.
	Required bool `json:"required,omitempty" yaml:"required,omitempty"`
	// MinSeconds, MaxSeconds and MaxMiB are the shortest, the longest and
	// the largest source the model takes, checked before the run.
	MinSeconds float64 `json:"min_seconds,omitempty" yaml:"min_seconds,omitempty"`
	MaxSeconds int     `json:"max_seconds,omitempty" yaml:"max_seconds,omitempty"`
	MaxMiB     int     `json:"max_mib,omitempty" yaml:"max_mib,omitempty"`
	// KeepsLength: the result is as long as the source, so the source's
	// length sets the price.
	KeepsLength bool `json:"keeps_length,omitempty" yaml:"keeps_length,omitempty"`
	// Durations are the only lengths the model adds to a source, or to a
	// video of its own it continues, where those are fewer than it lists:
	// Gemini Omni 1.2 extends a clip by 3 to 10 s.
	Durations []float64 `json:"durations,omitempty" yaml:"durations,omitempty"`
	// ReadsSeconds is the most of a longer source the model reads and the
	// provider bills: fal.ai sends Muse Video 2 Extend only the last 30 s
	// of the clip it continues. 0 when it reads the whole source.
	ReadsSeconds float64 `json:"reads_seconds,omitempty" yaml:"reads_seconds,omitempty"`
}

func (s SourceVideo) empty() bool {
	return !s.Required && s.MinSeconds == 0 && s.MaxSeconds == 0 && s.MaxMiB == 0 && !s.KeepsLength && len(s.Durations) == 0 && s.ReadsSeconds == 0
}

// Length is a range of seconds.
type Length struct {
	Min int `json:"min" yaml:"min"`
	Max int `json:"max" yaml:"max"`
}

// Any stands for any value: of the resolution in PriceHints.Tokens, of a
// setting in PriceHints.Variants.
const Any = "*"

// PriceHints is what the price estimate needs beyond the listed rates.
type PriceHints struct {
	// Tokens is how many tokens a billable takes per image, by the value of
	// the resolution setting, or Any. Output video counts per second.
	Tokens map[string]map[string]int `json:"tokens,omitempty" yaml:"tokens"`
	// OpenAITokens is the base of OpenAI's image token formula by quality,
	// from the official calculator.
	OpenAITokens map[string]int `json:"openai_tokens,omitempty" yaml:"openai_tokens"`
	// OpenAITokenFactor multiplies the formula's tokens by quality, rounded
	// to the nearest, as the calculator does for GPT Image 2.6: the same
	// base as 2.5, times 4.2 at low and 3.3 at medium. A quality it does not
	// name keeps the formula's count.
	OpenAITokenFactor map[string]float64 `json:"openai_token_factor,omitempty" yaml:"openai_token_factor"`
	// OpenAIInputPatches is the most 32 px patches an input image of GPT
	// Image 2 and 2.5 takes, one token each, as counted on OpenAI's forum
	// (internal/price, openAIInputTokens). It wins over InputTokensPerMP.
	OpenAIInputPatches int `json:"openai_input_patches,omitempty" yaml:"openai_input_patches"`
	// InputTokensPerMP is how many tokens an input image takes per
	// megapixel, for a model that counts them by the image's size. It wins
	// over Tokens[input_image] when the sizes are known.
	InputTokensPerMP float64 `json:"input_tokens_per_mp,omitempty" yaml:"input_tokens_per_mp"`
	// Variants says when a price variant applies: when every listed setting
	// has its value, Any meaning any value. A variant not listed applies when
	// its parts are chosen values, as low_1k is quality low at resolution 1K.
	Variants map[string]map[string]any `json:"variants,omitempty" yaml:"variants"`
	// Skip names billables framy never sends, with the reason.
	Skip map[string]string `json:"skip,omitempty" yaml:"skip"`
	// From: the listed rates are the least a run costs, and the provider
	// sets the rest after it, as Riverflow 2.5 does.
	From string `json:"from,omitempty" yaml:"from"`
	// UpTo: the listed rates are read at the most a run takes, and the
	// provider bills what it took, as Unlimited SVG does.
	UpTo string `json:"up_to,omitempty" yaml:"up_to"`
	// Count names the setting that says how many pictures a run makes, for a
	// model that takes it in place of n: the layers of a split.
	Count string `json:"count,omitempty" yaml:"count"`
	// FreeImages: a per-image price starts after this many images, as
	// OpenRouter's page says of HeyGen ("after first 2") and Hailuo H3
	// ("first 5 free"); the SKU's name does not say it.
	FreeImages int `json:"free_images,omitempty" yaml:"free_images"`
	// Sizes is the width and height a video model makes, as "864x496", by
	// resolution and then aspect ratio. Seedance bills tokens by the size it
	// makes, and Seedance 2.0 makes 864×496 at 480p 16:9 where OpenRouter
	// lists 854×480.
	Sizes map[string]map[string]string `json:"sizes,omitempty" yaml:"sizes"`
	// ClipMinSeconds: a reference clip is billed as at least this long, as
	// Seedance 2.0 Mini billed a 2 s clip as 3 s.
	ClipMinSeconds float64 `json:"clip_min_seconds,omitempty" yaml:"clip_min_seconds"`
	// FreeClips: the reference clips are not billed beside the output, as
	// FLUX 3.1 Video and Magi 2 on fal.ai bill the seconds made only. It
	// says why. Without it a clip's seconds are taken as billed.
	FreeClips string `json:"free_clips,omitempty" yaml:"free_clips"`
	// Unlisted are lines the provider bills that OpenRouter's listing of the
	// model leaves out, as the model's own page on OpenRouter states them:
	// FLUX.2 Pro's input megapixels. The estimate adds each to a route that
	// lists prices but no line of that billable and unit.
	Unlisted []Price `json:"unlisted,omitempty" yaml:"unlisted"`
	// Long says when a video model's long_* SKUs apply, which their names
	// do not: HeyGen Video's are "Video Output (over 15 s)" on OpenRouter's
	// page. Without it a long SKU stays a maybe.
	Long *LongRate `json:"long,omitempty" yaml:"long"`
	// Units says what a voice model's rates are per, by billable, where
	// the shape of OpenRouter's two rates would read otherwise
	// (speechPrices): Fish bills a UTF-8 byte of the text, so a Cyrillic
	// letter costs two. Build writes them on the offer's prices.
	Units map[string]string `json:"-" yaml:"units"`
	// AudioTokensPerSecond is how many tokens a second of speech takes, for
	// a voice model billed in audio tokens: Gemini's 25.
	AudioTokensPerSecond float64 `json:"audio_tokens_per_second,omitempty" yaml:"audio_tokens_per_second"`
}

// Billables and units of a voice model's prices. OpenRouter lists a speech
// model's rates as a prompt and a completion rate and does not say per
// what (2 December 2026); its guide does: a character of the text for most,
// a token of the text and of the audio for Gemini, a second of the audio
// for Seed Audio. The sync writes them so (speechPrices), and the overlay
// says otherwise where a maker bills another way (PriceHints.Units).
const (
	InputText     = "input_text"
	InputAudio    = "input_audio"
	InputVideo    = "input_video"
	OutputAudio   = "output_audio"
	UnitCharacter = "character"
	UnitByte      = "byte"
	UnitToken     = "token"
	UnitSecond    = "second"
	// UnitCharacterCJK2 is a character, a Han ideograph counted as two, as
	// Alibaba bills Qwen and BytePlus billed Seed-TTS 2.0 (kana, Hangul and
	// every other character once). Where a maker's rule is not known for
	// sure it errs on the dear side.
	UnitCharacterCJK2 = "character_cjk2"
	// UnitCharacterCJK3 is a character, a Han ideograph counted as three and
	// kana as two and a half, as StepFun bills StepAudio (its pricing
	// details, read 16 December 2026). A kanji counts as Han, which errs on
	// the dear side for Japanese.
	UnitCharacterCJK3 = "character_cjk3"
)

// LongRate is when a video is billed at its long rate.
type LongRate struct {
	// AfterSeconds is the length past which the long rate applies.
	AfterSeconds float64 `json:"after_seconds" yaml:"after_seconds"`
	// Undiscounted: OpenRouter's discount leaves the long rate out, as the
	// model's page marks it.
	Undiscounted bool `json:"undiscounted,omitempty" yaml:"undiscounted"`
}

// Traits is what the overlay knows about a model and no API says.
type Traits struct {
	Effort      *Effort      `json:"effort,omitempty"`
	References  *References  `json:"references,omitempty"`
	SourceVideo *SourceVideo `json:"source_video,omitempty"`
	// PicksLength: the model chooses the video's length within this range,
	// so the price is known only up to its top.
	PicksLength *Length     `json:"picks_length,omitempty"`
	Price       *PriceHints `json:"price,omitempty"`
	// Continue: a finished result can be continued or edited on the same
	// model, through previous_job_id or Omni's previous_interaction_id.
	Continue bool   `json:"continue,omitempty"`
	Faces    string `json:"faces,omitempty"`
	// Deprecated: the maker said the model goes away. A successor of the
	// same family outdates it in the picker.
	Deprecated *Deprecation `json:"deprecated,omitempty"`
	// Family is the model's place among its kin in the picker.
	Family *Family `json:"family,omitempty"`
	// FastOf: the model is a faster mode of that one, at its own price. The
	// picker shows it as a switch of that model, not as a model of its own.
	FastOf string `json:"fast_of,omitempty"`
	// Fast is the model's faster mode: the one whose FastOf names it. Build
	// fills it.
	Fast string `json:"fast,omitempty"`
	// EditOf: the model is the same maker's model run on a clip of the
	// person's, at its own endpoint and price (Kling 4.0 Video Edit for
	// Kling 4.0); ExtendOf the same for a clip it goes on from (HappyWan
	// Extend for HappyWan). The picker shows only that model; the site runs
	// this one when a clip to edit or extend is attached. Edit and Extend
	// are the other way round, which Build fills.
	EditOf   string `json:"edit_of,omitempty"`
	Edit     string `json:"edit,omitempty"`
	ExtendOf string `json:"extend_of,omitempty"`
	Extend   string `json:"extend,omitempty"`
	// Tool names what a model with no family does to a file of the person's,
	// such as upscale: it makes nothing of its own, so the picker keeps it in
	// a group of its own, after the makers.
	Tool string `json:"tool,omitempty"`
	// Recommend is where the picker suggests the model first, by situation,
	// 1 for the first suggestion. Build fills it from the overlay.
	Recommend map[string]int `json:"recommend,omitempty"`
	// ShortID is the name an agent may use instead of the id: the part after
	// the slash, unless the overlay names another. Build fills it; a shown
	// model that would share one with another and does not keep it (shortIDs)
	// has none, which Build marks as the id itself.
	ShortID string `json:"short_id,omitempty"`
	// Mark is the site's mark for the model where it is not its maker's
	// (the overlay's mark), kept with the traits so it needs no column.
	Mark string `json:"mark,omitempty"`
	// Speaking is what the overlay knows of a voice model.
	Speaking *Speaking `json:"speaking,omitempty"`
	// PaidTwin is, for a model OpenRouter serves only free (Upstream.FreeOnly),
	// the paid model whose voices and settings it takes (the overlay's
	// params_from), and for a model with a free route the overlay's
	// paid_twin: the one to run once OpenRouter's daily limit on free
	// models is spent on the person's key (jobs.FreeDaily). Build fills it.
	PaidTwin string `json:"paid_twin,omitempty"`
}

// Speaks reports whether the voice model speaks the language, a BCP 47
// primary subtag such as en or be: known is false where the overlay has no
// list of the maker's (Speaking.Languages), which says nothing either way.
func Speaks(m Model, lang string) (yes, known bool) {
	sp := m.Traits.Speaking
	if sp == nil || len(sp.Languages) == 0 {
		return false, false
	}
	return slices.Contains(sp.Languages, lang), true
}

// Speaking is what the overlay knows of a text-to-speech model and no API
// says (docs/design.md, Voice).
type Speaking struct {
	// Languages are those the model speaks, as BCP 47 primary language
	// subtags (en, uk, yue), from the maker's own list: OpenRouter documents
	// a languages field on its speech models and serves none (2 December
	// 2026). Empty when the maker publishes no list.
	Languages []string `json:"languages,omitempty" yaml:"languages"`
	// LanguageFrom is how the model takes the language: LanguageText,
	// LanguageVoice or LanguageSetting.
	LanguageFrom string `json:"language_from,omitempty" yaml:"language_from"`
	// MaxChars is the longest text one run takes, and MaxSeconds the
	// longest voice it makes, where the maker caps them.
	MaxChars   int     `json:"max_chars,omitempty" yaml:"max_chars"`
	MaxSeconds float64 `json:"max_seconds,omitempty" yaml:"max_seconds"`
	// ModelPicksLength: the length of the voice does not follow from the
	// text, as Seed Audio's prompt describes a scene, so a voice billed by
	// its length is priced "up to" MaxSeconds, which it then needs.
	ModelPicksLength bool `json:"model_picks_length,omitempty" yaml:"model_picks_length"`
}

// SpeechTextCap is the longest text a voice run takes on any model: its
// answer has to come within the request's 10 minutes (docs/design.md, Voice,
// Length of a text), and 10,000 characters is HeyGen's own cap, below the
// 40,000 ElevenLabs Flash takes. It is to follow the times seen.
const SpeechTextCap = 10000

// TextLimit is the longest text, in Unicode characters, one run of the offer
// takes: SpeechTextCap, or the model's own limit where the overlay knows a
// lower one. 0 for an offer that is no voice. It is per offer, since two
// offers of one model can differ (SpaceXSI's own takes 60,000 characters,
// OpenRouter's 15,000); both are above the cap today.
func TextLimit(m Model, of Offer) int {
	if of.Kind != Speech && m.Kind != Speech {
		return 0
	}
	limit := SpeechTextCap
	if sp := m.Traits.Speaking; sp != nil && sp.MaxChars > 0 {
		limit = min(limit, sp.MaxChars)
	}
	for _, r := range of.Routes {
		if r.TextLimit > 0 {
			limit = min(limit, r.TextLimit)
		}
	}
	return limit
}

// How a voice model takes the language of its text.
const (
	// LanguageText: the model hears it in the words.
	LanguageText = "text"
	// LanguageVoice: each voice speaks its own language.
	LanguageVoice = "voice"
	// LanguageSetting: a setting of the request names it, beside the words.
	LanguageSetting = "setting"
)

// Family is a model's place among its kin, for the picker: one row per
// family with the variants inside, the outdated ones apart. The overlay
// gives the first six fields; Build fills the rest from the models the
// catalog shows.
type Family struct {
	// ID names one of the overlay's families.
	ID string `json:"id" yaml:"id"`
	// Gen is the generation, a version such as "2.5", and Tier the variant
	// within it, one of the overlay's tiers.
	Gen  string `json:"gen" yaml:"gen"`
	Tier string `json:"tier" yaml:"tier"`
	// Label is the variant's name inside the family's row: "2.5 Pro".
	Label string `json:"label" yaml:"label"`
	// Line and Format split a family whose variants differ in more than
	// generation and tier: Qwen-Audio's line next, the format vector of a
	// model that writes SVG.
	Line   string `json:"line,omitempty" yaml:"line"`
	Format string `json:"format,omitempty" yaml:"format"`
	// Tool names what a variant does to a file of the person's rather than
	// make one, such as edit or upscale: the maker's tool joins the row of
	// its model, after the models, and only a newer tool of the same name
	// outdates it. vector, utility and styles are Recraft's ways for a model
	// to draw, which its maker lists as models too: a switch that stays on
	// from one version to the next. A style drawn as SVG is styles with
	// the format vector, both switches on.
	Tool string `json:"tool,omitempty" yaml:"tool"`
	// Of is the one model of the family a tool belongs to, where its maker
	// says which (Nano Banana 3 Upscale): the site shows it as a switch of
	// that model. A tool of no version its maker names (LTX 2.5 Upscale, of
	// Pro or of Fast) has none, and is chosen beside the models.
	Of string `json:"of,omitempty" yaml:"of"`
	// Rare: a tool few people need, which the site folds away under "More
	// tools" of the model's card.
	Rare bool `json:"rare,omitempty" yaml:"rare"`
	// Keep says why no newer variant outdates this one: what it does that
	// they do not, or that it came out after them.
	Keep string `json:"-" yaml:"keep"`

	// Name is the family's own name, from the overlay's families.
	Name string `json:"name" yaml:"-"`
	// Rank is the place in the family's row, 0 first: the newest
	// generation, then the highest tier. An update of one tier (4.1.1) is of
	// the generation it updates.
	Rank int `json:"rank" yaml:"-"`
	// Default: the variant the family opens on.
	Default bool `json:"default,omitempty" yaml:"-"`
	// OutdatedBy is the current model that took this one's place: of a newer
	// generation, at the same tier, line and format, or at any tier when
	// this one is the plain variant. Never written by hand.
	OutdatedBy string `json:"outdated_by,omitempty" yaml:"-"`
}

// PlainTier is the tier of a variant with no tier in its name, as GPT Image 2
// or MAI-Image 2.7: any newer generation outdates it.
const PlainTier = "std"

// Situations the picker suggests models for, in the overlay's recommend.
const (
	// ForImage: an image from text, or from up to five photos.
	ForImage = "image"
	// ForManyPhotos: an image from more than five photos.
	ForManyPhotos = "many_photos"
	ForVideo      = "video"
	// ForVideoEdit: a video made from an attached one.
	ForVideoEdit = "video_edit"
	// ForSpeech: a voice. The first suggestion that speaks the person's
	// language is the one the composer opens a voice on (docs/design.md, Voice).
	ForSpeech = "speech"
)

// Situations are the situations the picker suggests models for, in the
// order the site lists them.
var Situations = []string{ForImage, ForManyPhotos, ForVideo, ForVideoEdit, ForSpeech}

// situations are the kinds of model each situation suggests.
var situations = map[string]Kind{ForImage: Image, ForManyPhotos: Image, ForVideo: Video, ForVideoEdit: Video, ForSpeech: Speech}

// Model is what a person picks: one model, offered by one or more providers.
type Model struct {
	ID          string
	Kind        Kind
	Name        string
	Maker       string
	Description string
	Featured    bool
	Traits      Traits
	Hidden      string
	Offers      []Offer
}

// ShortIDOf is the model's short id (Traits.ShortID): for a model saved
// before short ids were, the part of its id after the slash. It is empty
// for a model that left its short id to another.
func ShortIDOf(m Model) string {
	switch m.Traits.ShortID {
	case m.ID:
		return ""
	case "":
		return defaultShortID(m.ID)
	}
	return m.Traits.ShortID
}

func defaultShortID(id string) string {
	if i := strings.LastIndexByte(id, '/'); i >= 0 && i < len(id)-1 {
		return id[i+1:]
	}
	return id
}

// Snapshot is the whole catalog as the sources describe it now.
type Snapshot struct {
	Models []Model
	// Keep lists offers whose details could not be fetched this time: the
	// store leaves their rows as they are instead of disabling them.
	Keep []string
	// KeepKinds are the kinds whose listing was not read this time
	// (Upstream.Unread): the store leaves every row of an offer of such a
	// kind as it is, hidden ones included, whatever the snapshot has.
	KeepKinds []Kind
	// Warnings are mismatches between the overlay and the sources, such as a
	// featured model that left OpenRouter. They do not stop a sync.
	Warnings []string
	// Untaken says, one line per id, what OpenRouter's /models lists as an
	// image, a video or a voice that the sync took for no model and the
	// overlay does not hide: a model nobody can pick, such as a free-only
	// one the overlay does not describe. Undescribed are the models taken
	// from OpenRouter that have no entry in the overlay and are not hidden:
	// a new model comes without a family, languages or a mark. Neither stops
	// a sync; it logs each.
	Untaken     []string
	Undescribed []string
	// FilesSHA256 is the Files.SHA256 of the files it was built from; the
	// store keeps it beside the time of the sync.
	FilesSHA256 string
}

// Offers returns every offer of the snapshot.
func (s Snapshot) Offers() []Offer {
	var out []Offer
	for _, m := range s.Models {
		out = append(out, m.Offers...)
	}
	return out
}
