// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultOpenRouterBase is OpenRouter's API. Its catalogs need no key.
const DefaultOpenRouterBase = "https://openrouter.ai/api/v1"

// maxBody bounds one catalog response; the largest is about 100 KB.
const maxBody = 8 << 20

// OpenRouterSource reads OpenRouter's public catalogs:
//
//   - /images/models, and /images/models/{id}/endpoints for each image model,
//     which holds the exact price of every upstream route;
//   - /videos/models, with the parameters and pricing_skus of every video model;
//   - /audio/speech/models, with the parameters of every voice model and of
//     each of its upstreams;
//   - /models, the only one that carries expiration_date;
//   - /models/{id}/endpoints for every model, the only one that carries a
//     discount off the listed price (pricing.discount, per upstream), and
//     a voice model's rates per upstream; and of a free variant or a
//     free-only model's free id, whose upstreams serve it.
type OpenRouterSource struct {
	Base      string
	HTTP      *http.Client
	UserAgent string
	// Parallel bounds the endpoint requests in flight.
	Parallel int
	// Now is the clock that says whether a free variant has left; time.Now
	// when nil.
	Now func() time.Time
}

// Upstream is what one fetch saw.
type Upstream struct {
	Offers []Offer
	// Partial lists offers whose details could not be read this time: an
	// image model's endpoints, or a model's entry in a listing that did not
	// decode. The store keeps what it had for them.
	Partial []string
	// Why says, by offer id, why an offer in Partial was not read.
	Why map[string]string
	// Unreadable lists the entries of a listing that did not decode and
	// whose model cannot be named, so nothing is kept for them.
	Unreadable []string
	// NoDiscount lists offers whose discount could not be read. They are
	// saved with none, so their price errs on the dear side until the next
	// sync.
	NoDiscount []string
	// FreeOnly are the models OpenRouter lists only as a free id
	// (freeOnly): each an offer under the id without ":free", whose every
	// route is the free id at no price, with no settings of its own. Build
	// takes one only where the overlay names the model whose settings it
	// takes (ModelOverlay.ParamsFrom).
	FreeOnly []Offer
	// Listed is every model /models lists, by id, with the kind it makes,
	// "" for none of framy's: Build names one the sync took for no model
	// and the overlay does not hide (Snapshot.Untaken).
	Listed map[string]Kind
	// NoUpstream lists the video offers whose one upstream could not be
	// read, as their discount could not. A build carries the upstream over
	// from the catalog before (BuildAfter), so one failed read does not take
	// a video's own settings off its card; an answer that names no single
	// upstream does.
	NoUpstream []string
	// Unread names, by kind, a listing that failed or came back empty, and
	// why. Every offer of that kind stays as the store has it, as one in
	// Partial does (Snapshot.KeepKinds): OpenRouter's speech list failing
	// keeps the voices and refreshes the images and the videos.
	Unread map[Kind]string
}

// unread marks a kind whose listing was not read.
func (up *Upstream) unread(kind Kind, why string) {
	if up.Unread == nil {
		up.Unread = map[Kind]string{}
	}
	up.Unread[kind] = why
}

type orListing struct {
	Data []json.RawMessage `json:"data"`
}

type orImageModel struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Created      int64  `json:"created"`
	Architecture struct {
		InputModalities []string `json:"input_modalities"`
	} `json:"architecture"`
	SupportedParameters map[string]Param `json:"supported_parameters"`
}

type orEndpoints struct {
	Endpoints []struct {
		ProviderSlug        string           `json:"provider_slug"`
		SupportedParameters map[string]Param `json:"supported_parameters"`
		Passthrough         []string         `json:"allowed_passthrough_parameters"`
		Pricing             []Price          `json:"pricing"`
	} `json:"endpoints"`
}

// orModelEndpoints is the answer of /models/{id}/endpoints. Its tag is the
// provider_slug of the Images API's endpoints, and of the speech API's.
type orModelEndpoints struct {
	Data struct {
		Endpoints []struct {
			Tag     string `json:"tag"`
			Pricing struct {
				Discount float64 `json:"discount"`
				// Prompt and Completion are a voice model's rates, read
				// only for one (speechPrices).
				Prompt     orAmount `json:"prompt"`
				Completion orAmount `json:"completion"`
			} `json:"pricing"`
		} `json:"endpoints"`
	} `json:"data"`
}

// orAmount is a rate OpenRouter writes as a decimal string, "0.000015".
// One that is not a number is no rate: it never fails the answer around
// it, which carries the discounts of every kind.
type orAmount struct {
	USD float64
	OK  bool
}

func (a *orAmount) UnmarshalJSON(b []byte) error {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	var f float64
	var err error
	switch x := v.(type) {
	case string:
		f, err = strconv.ParseFloat(strings.TrimSpace(x), 64)
	case float64:
		f = x
	default:
		return nil
	}
	if err == nil && f >= 0 && !math.IsInf(f, 0) && !math.IsNaN(f) {
		*a = orAmount{USD: f, OK: true}
	}
	return nil
}

// orSpeechModel is an entry of /audio/speech/models: the model's settings,
// the kinds of input it takes, and the same for each upstream that serves
// it, whose provider_slug is the tag of /models/{id}/endpoints.
type orSpeechModel struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Description      string             `json:"description"`
	Created          int64              `json:"created"`
	InputModalities  []orSpeechModality `json:"input_modalities"`
	OutputModalities []orSpeechModality `json:"output_modalities"`
	Endpoints        []struct {
		ProviderSlug     string             `json:"provider_slug"`
		InputModalities  []orSpeechModality `json:"input_modalities"`
		OutputModalities []orSpeechModality `json:"output_modalities"`
	} `json:"endpoints"`
}

type orSpeechModality struct {
	Type                string           `json:"type"`
	SupportedParameters map[string]Param `json:"supported_parameters"`
	// Turns, on the text input, is whether the input may be a list of turns
	// of several speakers: "optional" where it may (as of 8 December 2026
	// Gemini TTS and Fish Audio other than S1), absent where it may not.
	Turns string `json:"turns"`
}

// speechIgnored are settings OpenRouter lists on speech endpoints that framy
// never sends: stream_format (framy does not stream SSE audio),
// timestamp_granularities (framy discards timestamps) and separate_tracks
// (framy keeps one sound per run).
var speechIgnored = map[string]bool{
	"separate_tracks":         true,
	"stream_format":           true,
	"timestamp_granularities": true,
}

// params are the settings of the speech output. OpenRouter calls a setting
// it does not enumerate "unknown", as the instructions and Fish's voice ids:
// a text, here. Where the text input takes turns of several speakers, the
// voice of a second speaker (second_voice) is a setting too, with the
// voices of the first: framy's dialogue of two speakers, which the adapter
// sends as turns.
func speechParams(in, out []orSpeechModality) map[string]Param {
	for _, o := range out {
		if o.Type != "speech" {
			continue
		}
		params := make(map[string]Param, len(o.SupportedParameters)+1)
		for name, p := range o.SupportedParameters {
			if speechIgnored[name] {
				continue
			}
			if p.Type == "unknown" {
				p = Param{Type: Text}
			}
			params[name] = p
		}
		if voice, ok := params[VoiceParam]; ok && takesTurns(in) {
			voice.Required = false
			params[SecondVoiceParam] = voice
		}
		return params
	}
	return nil
}

// takesTurns says whether the text input may be a list of turns. Only
// "optional" is taken: a model that needed turns would refuse every run of
// one voice, and none does as of 8 December 2026.
func takesTurns(in []orSpeechModality) bool {
	return slices.ContainsFunc(in, func(m orSpeechModality) bool { return m.Type == "text" && m.Turns == "optional" })
}

func (m orSpeechModel) inputs() []string {
	var out []string
	for _, in := range m.InputModalities {
		if in.Type != "" && !slices.Contains(out, in.Type) {
			out = append(out, in.Type)
		}
	}
	return out
}

// speechPrices are a voice upstream's rates as price lines. OpenRouter
// lists a prompt and a completion rate and does not say per what; its text
// to speech guide does (2 December 2026): a rate of the prompt alone is per
// character of the text, as most models bill; of the completion alone, per
// second of the audio, as Seed Audio bills; both, per token of the text and
// of the audio, as Gemini bills. The overlay says otherwise where a maker
// bills another way (PriceHints.Units), as Fish bills UTF-8 bytes. A rate
// that is zero bills nothing; a route with no line has no price, which the
// estimate never takes for free.
func speechPrices(prompt, completion orAmount) []Price {
	in, out := prompt.OK && prompt.USD > 0, completion.OK && completion.USD > 0
	switch {
	case in && out:
		return []Price{
			{Billable: InputText, Unit: UnitToken, CostUSD: prompt.USD},
			{Billable: OutputAudio, Unit: UnitToken, CostUSD: completion.USD},
		}
	case in:
		return []Price{{Billable: InputText, Unit: UnitCharacter, CostUSD: prompt.USD}}
	case out:
		return []Price{{Billable: OutputAudio, Unit: UnitSecond, CostUSD: completion.USD}}
	}
	return nil
}

type orVideoModel struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	Description          string            `json:"description"`
	Created              int64             `json:"created"`
	Resolutions          []string          `json:"supported_resolutions"`
	Qualities            []string          `json:"supported_qualities"`
	AspectRatios         []string          `json:"supported_aspect_ratios"`
	Sizes                []string          `json:"supported_sizes"`
	Durations            []float64         `json:"supported_durations"`
	FrameImages          []string          `json:"supported_frame_images"`
	UpscaleFactor        *orRange          `json:"upscale_factor"`
	Creativity           []float64         `json:"creativity"`
	GenerateAudio        *bool             `json:"generate_audio"`
	Seed                 *bool             `json:"seed"`
	PricingSKUs          map[string]string `json:"pricing_skus"`
	PassthroughParameter []string          `json:"allowed_passthrough_parameters"`
	// Tasks are the values of task the model takes (generate, edit,
	// extend); null for a model that only generates.
	Tasks []string `json:"supported_tasks"`
	// RequiredInputs are the kinds of input every request must carry, such
	// as text and video for FLUX Video Edit; empty when none is.
	RequiredInputs []string `json:"required_input_modalities"`
}

type orRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

type orModel struct {
	ID string `json:"id"`
	// Name, Description and Created are read only for a free-only model
	// (freeOnly), which no other listing describes.
	Name         string `json:"name"`
	Description  string `json:"description"`
	Created      int64  `json:"created"`
	Architecture struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	ExpirationDate *string `json:"expiration_date"`
	// SupportedVoices lists the voices a speech model or its ":free" variant
	// speaks, where OpenRouter publishes them on /models.
	SupportedVoices []string `json:"supported_voices"`
	// Pricing is what /models lists, as decimal strings; read only for a
	// ":free" id, whose price must be zero.
	Pricing map[string]string `json:"pricing"`
}

// kind is what the model makes, by its output modalities; "" for none of
// framy's kinds.
func (m orModel) kind() Kind {
	out := m.Architecture.OutputModalities
	switch {
	case slices.Contains(out, "video"):
		return Video
	case slices.Contains(out, "speech"):
		return Speech
	case slices.Contains(out, "image"):
		return Image
	}
	return ""
}

// freeSuffix ends the id of a model's free variant at OpenRouter.
const freeSuffix = ":free"

// zeroPriced reports whether every price /models lists is zero, and it
// lists at least one.
func (m orModel) zeroPriced() bool {
	if len(m.Pricing) == 0 {
		return false
	}
	for _, v := range m.Pricing {
		if strings.TrimRight(strings.TrimRight(strings.TrimSpace(v), "0"), ".") != "" {
			return false
		}
	}
	return true
}

// Fetch reads every catalog. A listing that fails fails the fetch, so a bad
// hour changes nothing, except the speech list, whose failure leaves the
// voices as they were (Upstream.Unread) and refreshes the rest. A model whose entry does not decode, in any listing,
// or an image model whose endpoints fail, is left out and named in Partial,
// unless so many fail that the answer cannot be trusted: one field OpenRouter
// changes on one model keeps that model as it was and refreshes the rest.
func (s *OpenRouterSource) Fetch(ctx context.Context) (Upstream, error) {
	up := Upstream{Why: map[string]string{}}
	models, badMeta, err := listOf[orModel](ctx, s, "/models?output_modalities=image,video,speech", &up)
	if err != nil {
		return Upstream{}, err
	}
	meta := make(map[string]orModel, len(models))
	up.Listed = make(map[string]Kind, len(models))
	for _, m := range models {
		meta[m.ID] = m
		up.Listed[m.ID] = m.kind()
	}
	images, badImages, err := listOf[orImageModel](ctx, s, "/images/models", &up)
	if err != nil {
		return Upstream{}, err
	}
	videos, badVideos, err := listOf[orVideoModel](ctx, s, "/videos/models", &up)
	if err != nil {
		return Upstream{}, err
	}
	if len(images) == 0 || len(videos) == 0 {
		// An empty list is an outage, not every model leaving at once.
		return Upstream{}, fmt.Errorf("openrouter catalog: %d image and %d video models listed", len(images), len(videos))
	}
	// The voices are newer than the pictures and the clips, and their list
	// failing is no reason to leave those an hour behind: the voices are
	// left as they were (Upstream.Unread) and the rest is refreshed.
	voices, badVoices, err := listOf[orSpeechModel](ctx, s, "/audio/speech/models", &up)
	switch {
	case err != nil:
		up.unread(Speech, err.Error())
		voices, badVoices = nil, nil
	case len(voices) == 0:
		up.unread(Speech, "openrouter /audio/speech/models listed no model")
		badVoices = nil
	}
	// A model whose entry in /models did not decode lacks its input kinds
	// and its shutdown day: it is kept as it was too.
	keep := func(model string, why error) {
		id := OfferID(OpenRouter, model)
		if _, seen := up.Why[id]; !seen {
			up.Partial = append(up.Partial, id)
		}
		up.Why[id] = why.Error()
	}
	// A model a listing names, read or not, is no free-only model.
	inListing := map[string]bool{}
	for _, bad := range []map[string]error{badImages, badVideos, badVoices} {
		for _, model := range slices.Sorted(maps.Keys(bad)) {
			keep(model, bad[model])
			inListing[model] = true
		}
	}
	for _, m := range images {
		inListing[m.ID] = true
	}
	for _, m := range videos {
		inListing[m.ID] = true
	}
	for _, m := range voices {
		inListing[m.ID] = true
	}
	images = slices.DeleteFunc(images, func(m orImageModel) bool {
		if err, bad := badMeta[m.ID]; bad {
			keep(m.ID, err)
			return true
		}
		return false
	})
	videos = slices.DeleteFunc(videos, func(m orVideoModel) bool {
		if err, bad := badMeta[m.ID]; bad {
			keep(m.ID, err)
			return true
		}
		return false
	})
	voices = slices.DeleteFunc(voices, func(m orSpeechModel) bool {
		if err, bad := badMeta[m.ID]; bad {
			keep(m.ID, err)
			return true
		}
		return false
	})
	// A ":free" id is a free route of the model without the suffix, never a
	// model of its own: freeVariants and freeOnly read it from /models. The
	// speech list has also carried Fish's s3-pro:free and HeyGen's
	// heygen-voice-1-turbo:free since 15 December 2026, which made each a
	// second model with no price.
	images = slices.DeleteFunc(images, func(m orImageModel) bool { return strings.HasSuffix(m.ID, freeSuffix) })
	videos = slices.DeleteFunc(videos, func(m orVideoModel) bool { return strings.HasSuffix(m.ID, freeSuffix) })
	voices = slices.DeleteFunc(voices, func(m orSpeechModel) bool { return strings.HasSuffix(m.ID, freeSuffix) })

	routes, failed := s.endpoints(ctx, images)
	if len(failed)*2 > len(images) {
		return Upstream{}, fmt.Errorf("openrouter catalog: endpoints failed for %d of %d image models", len(failed), len(images))
	}
	var ids []string
	for _, m := range images {
		if _, bad := failed[m.ID]; !bad {
			ids = append(ids, m.ID)
		}
	}
	for _, m := range videos {
		ids = append(ids, m.ID)
	}
	for _, m := range voices {
		ids = append(ids, m.ID)
	}
	upstreams := s.upstreams(ctx, ids)
	discounts := make(map[string]discount, len(upstreams))
	for id, u := range upstreams {
		discounts[id] = u.discount()
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	frees := s.freeVariants(ctx, imageIDs(images), meta, now())
	freeVoices := s.freeVariants(ctx, voiceIDs(voices), meta, now())
	var unreadFree map[string]error
	up.FreeOnly, unreadFree = s.freeOnly(ctx, meta, inListing, up.Unread, now())
	for _, model := range slices.Sorted(maps.Keys(unreadFree)) {
		// Its upstream is not known this time: the store keeps what it had.
		keep(model, unreadFree[model])
	}

	for _, m := range images {
		id := OfferID(OpenRouter, m.ID)
		if err, bad := failed[m.ID]; bad {
			keep(m.ID, err)
			continue
		}
		d, ok := discounts[m.ID]
		if !ok {
			up.NoDiscount = append(up.NoDiscount, id)
		}
		up.Offers = append(up.Offers, Offer{
			ID:              id,
			Provider:        OpenRouter,
			ProviderModelID: m.ID,
			Kind:            Image,
			Name:            m.Name,
			Description:     m.Description,
			InputModalities: m.Architecture.InputModalities,
			Params:          m.SupportedParameters,
			Routes:          frees[m.ID].apply(d.apply(routes[m.ID])),
			ExpiresOn:       expiration(meta[m.ID].ExpirationDate),
			Created:         unixTime(m.Created),
		})
	}
	for _, m := range videos {
		d, ok := discounts[m.ID]
		if !ok {
			up.NoDiscount = append(up.NoDiscount, OfferID(OpenRouter, m.ID))
			up.NoUpstream = append(up.NoUpstream, OfferID(OpenRouter, m.ID))
		}
		up.Offers = append(up.Offers, Offer{
			ID:              OfferID(OpenRouter, m.ID),
			Provider:        OpenRouter,
			ProviderModelID: m.ID,
			Kind:            Video,
			Name:            m.Name,
			Description:     m.Description,
			InputModalities: union(meta[m.ID].Architecture.InputModalities, m.RequiredInputs),
			Params:          m.params(),
			Routes: d.apply([]Route{{
				Upstream:    d.only(),
				Passthrough: m.PassthroughParameter,
				SKUs:        m.PricingSKUs,
			}}),
			ExpiresOn: expiration(meta[m.ID].ExpirationDate),
			Created:   unixTime(m.Created),
		})
	}
	for _, m := range voices {
		// A voice's rates come only from its endpoints: one whose answer
		// failed keeps the price it had, rather than running unpriced.
		u, ok := upstreams[m.ID]
		if !ok {
			keep(m.ID, fmt.Errorf("openrouter /models/%s/endpoints: not read, so its rates are not known", m.ID))
			continue
		}
		var routes []Route
		for _, ep := range m.Endpoints {
			at := u.at(ep.ProviderSlug)
			routes = append(routes, Route{
				Provider: ep.ProviderSlug,
				Params:   speechParams(ep.InputModalities, ep.OutputModalities),
				Prices:   speechPrices(at.prompt, at.completion),
			})
		}
		up.Offers = append(up.Offers, Offer{
			ID:              OfferID(OpenRouter, m.ID),
			Provider:        OpenRouter,
			ProviderModelID: m.ID,
			Kind:            Speech,
			Name:            m.Name,
			Description:     m.Description,
			InputModalities: m.inputs(),
			Params:          speechParams(m.InputModalities, m.OutputModalities),
			// A voice's rate is what OpenRouter charges, its discount taken
			// off already: Simba 3.5's $11.25 a million characters is
			// Speechify's $15 less the 25% its endpoint names (2 December
			// 2026). Taking it off again would put the estimate low.
			Routes:    freeVoices[m.ID].apply(routes),
			ExpiresOn: expiration(meta[m.ID].ExpirationDate),
			Created:   unixTime(m.Created),
		})
	}
	return up, nil
}

func imageIDs(images []orImageModel) []string {
	out := make([]string, len(images))
	for i, m := range images {
		out[i] = m.ID
	}
	return out
}

func voiceIDs(voices []orSpeechModel) []string {
	out := make([]string, len(voices))
	for i, m := range voices {
		out[i] = m.ID
	}
	return out
}

// unixTime is a time OpenRouter gives in seconds, zero for none.
func unixTime(s int64) time.Time {
	if s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

// params turns a video model's fields into the same enum, range and boolean
// form the image models use. A flag that is null says nothing, so only a true
// one becomes a toggle.
func (m orVideoModel) params() map[string]Param {
	out := map[string]Param{}
	enum := func(name string, values []string) {
		if len(values) > 0 {
			out[name] = Param{Type: Enum, Values: anys(values)}
		}
	}
	enum("resolution", m.Resolutions)
	// FLUX 3.1 Video's low and high (OpenRouter, 10 December 2026), which
	// pick the rate as on FLUX 3.1 Image.
	enum("quality", m.Qualities)
	enum("aspect_ratio", m.AspectRatios)
	enum("size", m.Sizes)
	enum("frame_images", m.FrameImages)
	if len(m.Durations) > 0 {
		durations := slices.Clone(m.Durations)
		slices.Sort(durations)
		out["duration"] = Param{Type: Enum, Values: anys(durations)}
	}
	if r := m.UpscaleFactor; r != nil {
		out["upscale_factor"] = Param{Type: Range, Min: &r.Min, Max: &r.Max}
	}
	// The values themselves, not a range: BFL takes 0 or 1 and refuses 0.5.
	if len(m.Creativity) > 0 {
		out["creativity"] = Param{Type: Enum, Values: anys(m.Creativity)}
	}
	if m.GenerateAudio != nil && *m.GenerateAudio {
		out["generate_audio"] = Param{Type: Boolean}
	}
	if m.Seed != nil && *m.Seed {
		out["seed"] = Param{Type: Boolean}
	}
	// task says what the request does with a video it is given: generate
	// takes it as a reference, edit changes it, extend goes on from it.
	// Left out, each model keeps its earlier behaviour (OpenRouter, Video
	// Generation, 8 December 2026), so it has no default.
	enum("task", m.Tasks)
	return out
}

func anys[T any](values []T) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

func expiration(date *string) *time.Time {
	if date == nil || *date == "" {
		return nil
	}
	t, err := time.Parse(time.DateOnly, (*date)[:min(len(*date), len(time.DateOnly))])
	if err != nil {
		return nil
	}
	return &t
}

// endpoints reads the routes of every image model, a few at a time.
func (s *OpenRouterSource) endpoints(ctx context.Context, images []orImageModel) (map[string][]Route, map[string]error) {
	parallel := max(s.Parallel, 1)
	var (
		mu     sync.Mutex
		routes = map[string][]Route{}
		failed = map[string]error{}
		wg     sync.WaitGroup
		slots  = make(chan struct{}, parallel)
	)
	for _, m := range images {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var e orEndpoints
			// An empty list is an answer: the model is listed but cannot run
			// on the Images API, as meta/muse-image until November 2026.
			// Build hides it.
			err := s.get(ctx, "/images/models/"+escapeID(m.ID)+"/endpoints", &e)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed[m.ID] = err
				return
			}
			for _, ep := range e.Endpoints {
				routes[m.ID] = append(routes[m.ID], Route{
					Provider:    ep.ProviderSlug,
					Params:      ep.SupportedParameters,
					Passthrough: ep.Passthrough,
					Prices:      ep.Pricing,
				})
			}
		})
	}
	wg.Wait()
	return routes, failed
}

// discount is what /models/{id}/endpoints says of one model: the discount of
// each upstream, by its tag.
type discount map[string]float64

// only is the tag of a model's one upstream, "" when it has several or the
// answer was not read. A video model's own options go under it
// (provider.options.<slug>), as an image route's go under its provider slug.
func (d discount) only() string {
	if len(d) != 1 {
		return ""
	}
	for tag := range d {
		return tag
	}
	return ""
}

// apply puts the discount on routes. An image route takes its upstream's,
// by the tag that is its provider slug. A route the answer does not name,
// and a video model's one route, take the smallest of the model's: a smaller
// discount errs on the dear side.
func (d discount) apply(routes []Route) []Route {
	if len(d) == 0 {
		return routes
	}
	least := 1.0
	for _, v := range d {
		least = min(least, v)
	}
	out := slices.Clone(routes)
	for i := range out {
		v, ok := d[out[i].Provider]
		if !ok || out[i].Provider == "" {
			v = least
		}
		if Discounted(v) {
			out[i].Discount = v
		}
	}
	return out
}

// upstream is what /models/{id}/endpoints says of one upstream of a model:
// its discount, and a voice model's two rates.
type upstream struct {
	discount           float64
	prompt, completion orAmount
}

// upstreams is the answer of /models/{id}/endpoints for one model, by tag.
type upstreams map[string]upstream

// at is the upstream of a voice model's route. The speech API and
// /models/{id}/endpoints name one upstream two ways at times: Mistral's
// route is mistral/eu in the one and mistral/zdr in the other (2 December
// 2026). A tag not found is matched by the provider before the slash, the
// dearest of those, so the price errs on the dear side; none, no rates.
func (u upstreams) at(tag string) upstream {
	if at, ok := u[tag]; ok {
		return at
	}
	base, _, _ := strings.Cut(tag, "/")
	var out upstream
	seen := false
	for _, other := range slices.Sorted(maps.Keys(u)) {
		if b, _, _ := strings.Cut(other, "/"); b != base {
			continue
		}
		at := u[other]
		out.prompt, out.completion = dearer(out.prompt, at.prompt, seen), dearer(out.completion, at.completion, seen)
		if seen {
			out.discount = min(out.discount, at.discount)
		} else {
			out.discount = at.discount
		}
		seen = true
	}
	return out
}

// discount is the discount of each upstream.
func (u upstreams) discount() discount {
	if u == nil {
		return nil
	}
	d := make(discount, len(u))
	for tag, at := range u {
		d[tag] = at.discount
	}
	return d
}

// upstreams reads /models/{id}/endpoints of every model, a few at a time. A
// model whose answer fails is left out of the map. Its image and video
// offers are saved with no discount: the price then errs on the dear side
// until the next sync, which is better than failing the sync for a figure
// that only lowers prices. A voice offer has its rates only there, so the
// fetch keeps it as it was (Fetch).
func (s *OpenRouterSource) upstreams(ctx context.Context, ids []string) map[string]upstreams {
	parallel := max(s.Parallel, 1)
	var (
		mu    sync.Mutex
		out   = make(map[string]upstreams, len(ids))
		wg    sync.WaitGroup
		slots = make(chan struct{}, parallel)
	)
	for _, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var e orModelEndpoints
			if err := s.get(ctx, "/models/"+escapeID(id)+"/endpoints", &e); err != nil {
				return
			}
			u := upstreams{}
			for _, ep := range e.Data.Endpoints {
				v := ep.Pricing.Discount
				if !Discounted(v) {
					v = 0
				}
				// Two endpoints of one tag: the smaller discount and the
				// dearer rates, so the price errs on the dear side.
				cur, seen := u[ep.Tag]
				if seen {
					v = min(v, cur.discount)
				}
				u[ep.Tag] = upstream{
					discount:   v,
					prompt:     dearer(cur.prompt, ep.Pricing.Prompt, seen),
					completion: dearer(cur.completion, ep.Pricing.Completion, seen),
				}
			}
			mu.Lock()
			defer mu.Unlock()
			out[id] = u
		})
	}
	wg.Wait()
	return out
}

// dearer is the higher of two rates, or b alone when a was not seen. A rate
// that was not read beside one that was is not known.
func dearer(a, b orAmount, seen bool) orAmount {
	switch {
	case !seen:
		return b
	case !a.OK || !b.OK:
		return orAmount{}
	case b.USD > a.USD:
		return b
	}
	return a
}

// freeAt is an image model's free variant and the upstreams that serve it,
// by the tag that is an image route's provider slug.
type freeAt struct {
	variant FreeVariant
	tags    []string
}

// apply puts the variant on the routes of the upstreams that serve it.
func (f freeAt) apply(routes []Route) []Route {
	if f.variant.Model == "" {
		return routes
	}
	out := slices.Clone(routes)
	for i := range out {
		if out[i].Provider != "" && slices.Contains(f.tags, out[i].Provider) {
			v := f.variant
			out[i].Free = &v
		}
	}
	return out
}

// freeVariants finds the image and voice models OpenRouter also lists at no
// price, as "<id>:free" on /models, and which upstreams serve them. The
// Images API lists no free variant, and the speech list some since 15
// December 2026, which Fetch leaves out, so /models/<id>:free/endpoints
// names the upstream. One whose price is not
// zero, that has left by now, or whose endpoints cannot be read is left
// out: a run then goes to the paid route, at the price the estimate showed.
// A free id of no listed model, as Fish's s3-pro:free, is read by freeOnly.
func (s *OpenRouterSource) freeVariants(ctx context.Context, ids []string, meta map[string]orModel, now time.Time) map[string]freeAt {
	out := map[string]freeAt{}
	for _, id := range ids {
		fm, ok := meta[id+freeSuffix]
		if !ok || !fm.zeroPriced() {
			continue
		}
		v := FreeVariant{
			Model:  fm.ID,
			Inputs: slices.DeleteFunc(slices.Clone(fm.Architecture.InputModalities), func(k string) bool { return k == "text" }),
			Voices: slices.Clone(fm.SupportedVoices),
		}
		if until := expiration(fm.ExpirationDate); until != nil {
			v.Until = until.Format(time.DateOnly)
		}
		if !v.Live(now) {
			continue
		}
		var e orModelEndpoints
		if err := s.get(ctx, "/models/"+escapeID(fm.ID)+"/endpoints", &e); err != nil {
			continue
		}
		var tags []string
		for _, ep := range e.Data.Endpoints {
			if ep.Tag != "" && !slices.Contains(tags, ep.Tag) {
				tags = append(tags, ep.Tag)
			}
		}
		if len(tags) > 0 {
			out[id] = freeAt{variant: v, tags: tags}
		}
	}
	return out
}

// freeOnly reads the models OpenRouter lists only as a free id: "<id>:free"
// on /models at no price, while no listing names <id>, as Fish's S3 Pro
// since 2 December 2026, which the speech list does not carry and whose
// paid id has no endpoint. Each becomes an offer of <id> whose routes are
// the upstreams of /models/<id>:free/endpoints, each with the free id as its
// variant and no price: a run goes to the free id and costs nothing. No API
// gives its settings; Build takes them from the model the overlay names
// (ModelOverlay.ParamsFrom). Only an image or a voice: a video has no free
// route. A free id whose kind's listing was not read is left out, since its
// paid model may be on that listing; one whose endpoints cannot be read is
// named in unread, so the store keeps what it had.
func (s *OpenRouterSource) freeOnly(ctx context.Context, meta map[string]orModel, listed map[string]bool, skip map[Kind]string, now time.Time) ([]Offer, map[string]error) {
	var out []Offer
	unread := map[string]error{}
	for _, id := range slices.Sorted(maps.Keys(meta)) {
		model, ok := strings.CutSuffix(id, freeSuffix)
		fm := meta[id]
		if !ok || model == "" || listed[model] || !fm.zeroPriced() {
			continue
		}
		kind := fm.kind()
		if _, unreadKind := skip[kind]; unreadKind || (kind != Image && kind != Speech) {
			continue
		}
		v := FreeVariant{
			Model:  id,
			Inputs: slices.DeleteFunc(slices.Clone(fm.Architecture.InputModalities), func(k string) bool { return k == "text" }),
			Voices: slices.Clone(fm.SupportedVoices),
		}
		if until := expiration(fm.ExpirationDate); until != nil {
			v.Until = until.Format(time.DateOnly)
		}
		if !v.Live(now) {
			continue
		}
		var e orModelEndpoints
		if err := s.get(ctx, "/models/"+escapeID(id)+"/endpoints", &e); err != nil {
			unread[model] = err
			continue
		}
		var routes []Route
		for _, ep := range e.Data.Endpoints {
			if ep.Tag == "" || slices.ContainsFunc(routes, func(r Route) bool { return r.Provider == ep.Tag }) {
				continue
			}
			variant := v
			routes = append(routes, Route{Provider: ep.Tag, Free: &variant})
		}
		if len(routes) == 0 {
			continue
		}
		out = append(out, Offer{
			ID:              OfferID(OpenRouter, model),
			Provider:        OpenRouter,
			ProviderModelID: model,
			Kind:            kind,
			// "Fish Audio: S3 Pro (free)": the price says it is free.
			Name:            strings.TrimSuffix(fm.Name, " (free)"),
			Description:     fm.Description,
			InputModalities: fm.Architecture.InputModalities,
			Routes:          routes,
			ExpiresOn:       expiration(fm.ExpirationDate),
			Created:         unixTime(fm.Created),
		})
	}
	return out, unread
}

// escapeID escapes each segment of "author/slug" and keeps the slash, which
// is part of the path.
func escapeID(id string) string {
	parts := strings.Split(id, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// listOf reads a {"data": [...]} listing an entry at a time. An entry that
// does not decode is named in bad by its model's id, so the caller keeps
// that model as it was rather than dropping it: a model missing from a
// snapshot is disabled. One whose id cannot be read either goes to
// up.Unreadable. More than half the entries failing is an error, since such
// an answer says more about OpenRouter than about its models.
func listOf[T any](ctx context.Context, s *OpenRouterSource, path string, up *Upstream) ([]T, map[string]error, error) {
	var l orListing
	if err := s.get(ctx, path, &l); err != nil {
		return nil, nil, err
	}
	out := make([]T, 0, len(l.Data))
	bad := map[string]error{}
	var unnamed []string
	for i, raw := range l.Data {
		var v T
		err := json.Unmarshal(raw, &v)
		if err == nil {
			out = append(out, v)
			continue
		}
		err = fmt.Errorf("openrouter %s: %w", path, err)
		var named struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &named) == nil && named.ID != "" {
			bad[named.ID] = err
			continue
		}
		unnamed = append(unnamed, fmt.Sprintf("entry %d: %v", i, err))
	}
	if failed := len(bad) + len(unnamed); failed*2 > len(l.Data) {
		return nil, nil, fmt.Errorf("openrouter %s: %d of %d entries do not decode", path, failed, len(l.Data))
	}
	up.Unreadable = append(up.Unreadable, unnamed...)
	return out, bad, nil
}

func (s *OpenRouterSource) get(ctx context.Context, path string, out any) error {
	base := strings.TrimRight(s.Base, "/")
	if base == "" {
		base = DefaultOpenRouterBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if s.UserAgent != "" {
		req.Header.Set("User-Agent", s.UserAgent)
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("openrouter %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return fmt.Errorf("openrouter %s: status %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("openrouter %s: %w", path, err)
	}
	return nil
}
