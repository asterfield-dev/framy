// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/fx"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/price"
	"github.com/asterfield-dev/framy/internal/providers/gemini"
	"github.com/asterfield-dev/framy/internal/voices"
	"github.com/asterfield-dev/framy/internal/web"
)

// Limits on what a request may carry. They keep a request from being a way
// to fill the database; the providers have limits of their own, and the
// adapters refuse what a provider would, before anything is paid.
const (
	maxPrompt   = 32000 // characters
	maxInputs   = 16
	maxSettings = 32
	maxSetting  = 1000 // bytes of a setting's name or text value
	// maxListSetting is the most values a list setting may hold.
	maxListSetting = 8
)

// Payers of a run: the free allowance, or the person's own connection.
const (
	payFree = "free"
	payKey  = "key"
)

// idempotencyKey is what a client may send as Idempotency-Key: a UUID, a
// random string or a counter, in the characters of those.
var idempotencyKey = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// createRequest is the body of POST /api/jobs.
type createRequest struct {
	// Offer is the id of an offer in the catalog: "openrouter:<model>".
	Offer  string `json:"offer"`
	Prompt string `json:"prompt"`
	// Settings carries a value for every control the composer shows. A run
	// on the free allowance gets the allowance's own settings added.
	Settings map[string]any `json:"settings"`
	// Inputs are ids of the person's files (POST /api/uploads, or an earlier
	// result), in the order the run takes them.
	Inputs []int64 `json:"inputs"`
	// Pay is "free" for the free allowance, or "key" for the person's own
	// connection to the offer's provider. It has no default: the person sees
	// which before the run starts, and so does the request.
	Pay string `json:"pay"`
	// Surface is "site" (the default) or "mini_app".
	Surface string `json:"surface"`
	// ShownUSD is the price the person saw before pressing Generate: the
	// figure of the quote's label, usd, or max_usd for "up to". A run on
	// their own key whose price would now show higher is refused with 409
	// price_changed and the new estimate, and waits for another press. A
	// lower price runs as it is. A run on a key needs it: without it the
	// person saw no price, and the answer is price_changed with the price,
	// unless framy cannot price the run either. A free run needs none.
	ShownUSD *float64 `json:"shown_usd"`
	// Continues is the id of a finished job of the person's whose video this
	// run continues, on the model that made it, where the catalog says the
	// model continues one (continue in its traits). 0 for none.
	Continues int64 `json:"continues"`
	// CustomVoice is the id of a voice the person keeps (GET /api/voices)
	// that a voice run speaks with, on a model of the voice's provider. 0
	// for none.
	CustomVoice int64 `json:"custom_voice"`
	// VoiceConsent is the consent_version of the wording the person
	// confirmed: that the voice is theirs or that they may use it. A voice
	// run that clones from a sound among its inputs, or speaks with a
	// custom voice, is refused with 422 voice_consent without it.
	VoiceConsent string `json:"voice_consent"`
}

// create answers POST /api/jobs: 202 with the job at once. The run happens
// later, in a worker, and the client follows it.
func (a *API) create(w http.ResponseWriter, r *http.Request) {
	user, ok := a.person(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	if !idempotencyKey.MatchString(key) {
		badRequest("Idempotency-Key", "send an Idempotency-Key header of 1 to 128 letters, digits and . _ : -; a repeated request with the same key starts nothing").write(w)
		return
	}
	// The key is the person's own: two people who send the same one start
	// two jobs.
	dedupe := "web:" + strconv.FormatInt(user, 10) + ":" + key

	// A request that started a job already is answered with that job, before
	// anything else is checked: what it was (an offer, a connection) may have
	// changed since.
	if id, found, err := a.data.ByKey(ctx, dedupe); err != nil {
		a.internal(w, r, err)
		return
	} else if found {
		a.accepted(w, r, user, id, false)
		return
	}

	req, aerr := decode(r)
	if aerr != nil {
		aerr.write(w)
		return
	}
	p, aerr, err := a.prepare(r, user, req, &connList{})
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if aerr != nil {
		aerr.write(w)
		return
	}
	lang := a.language(ctx, r, user)
	quote, err := a.quote(r, user, lang)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if !p.n.Free && unseen(*p.n.Estimate, req.ShownUSD, quote, lang) {
		priceChanged(*p.n.Estimate, req.ShownUSD, quote, lang).write(w)
		return
	}
	n := p.n
	n.DedupeKey = dedupe
	// A price shown in dollars alone keeps no rate.
	if quote.Code != fx.USD {
		n.FX = &quote
	}
	id, created, err := a.cfg.Queue.Enqueue(ctx, n)
	if err != nil {
		a.refused(w, r, lang, err)
		return
	}
	a.accepted(w, r, user, id, created)
}

// priceChanged is the answer to a run whose price the person did not see:
// it would now show higher than the one they saw, or none came with the run.
// It carries the estimate, to show and ask again.
func priceChanged(e price.Estimate, shownUSD *float64, quote fx.Quote, lang string) *apiError {
	shown := estimateJSONOf(e.USD, &e, quote.Code, quote.PerUSD, lang)
	if quote.Code != fx.USD {
		shown.RateDate = quote.Date.Format(time.DateOnly)
	}
	msg := "the price is higher than the one shown; show the new one and ask again"
	if shownUSD == nil {
		msg = "a run on a key needs shown_usd, the price shown; show this one and ask again"
	}
	return newError(http.StatusConflict, codePriceChanged, msg).with("estimate", shown)
}

// prepared is a run checked and priced, ready to queue: the job without its
// dedupe key and rate, and what prices it again with other settings.
type prepared struct {
	n      jobs.New
	m      catalog.Model
	offer  catalog.Offer
	inputs []InputAsset
	source *InputAsset
}

// priceWith is the price of the run with these settings instead.
func (p prepared) priceWith(settings map[string]any) price.Estimate {
	return price.Of(p.m, p.offer, priceRequest(p.m, p.n.Prompt, settings, p.inputs, p.source))
}

// connList reads the person's connections once for all the runs of a
// request.
type connList struct {
	list []keys.Connection
	read bool
}

// prepare checks and prices a run of POST /api/jobs, or a frame of POST
// /api/batches, as checkCreate left it. An *apiError is the client's
// mistake or a refusal to answer with; an error is framy's own.
func (a *API) prepare(r *http.Request, user int64, req createRequest, conns *connList) (prepared, *apiError, error) {
	ctx := r.Context()
	m, offer, err := a.cfg.Store.Offer(ctx, req.Offer)
	if errors.Is(err, db.ErrNoOffer) {
		return prepared{}, newError(http.StatusUnprocessableEntity, codeUnknownOffer, "no such offer, or it is not offered now"), nil
	}
	if err != nil {
		return prepared{}, nil, err
	}
	settings := req.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	if aerr := checkSettings(m, offer, settings); aerr != nil {
		return prepared{}, aerr, nil
	}
	if name, v := catalog.RefusedText(offer, settings); name != "" {
		return prepared{}, newError(http.StatusBadRequest, agentapi.ErrBadValue,
			fmt.Sprintf("%s does not take the %s %q", m.ID, name, v)).with("field", name), nil
	}
	isFree := req.Pay == payFree
	if isFree {
		plan, ok := free.PlanOf(offer.ID)
		if !ok {
			return prepared{}, a.notFree(ctx, m, offer.ID), nil
		}
		// The allowance's settings are not the client's to know: a run that
		// leaves one out gets it, and one that sets it to something else is
		// refused by the allowance. A video from a start frame says so.
		fillFree(settings, plan, len(req.Inputs))
	} else {
		if !conns.read {
			if conns.list, err = a.connections(r, user); err != nil {
				return prepared{}, nil, err
			}
			conns.read = true
		}
		if aerr := checkConnectionFor(conns.list, offer); aerr != nil {
			return prepared{}, aerr, nil
		}
	}
	var source *InputAsset
	if req.Continues != 0 {
		c, aerr := a.continuation(r, user, req.Continues, m, offer, isFree)
		if aerr != nil {
			return prepared{}, aerr, nil
		}
		settings[c.setting], source = c.providerJobID, &c.video
	}
	inputs, err := a.data.Inputs(ctx, user, req.Inputs)
	if err != nil {
		return prepared{}, nil, err
	}
	if len(inputs) != len(req.Inputs) {
		return prepared{}, newError(http.StatusUnprocessableEntity, codeUnknownInput, "an input is not one of your files"), nil
	}
	if aerr := checkLengths(inputs); aerr != nil {
		return prepared{}, aerr, nil
	}
	files := countOf(settings, inputs, nil)
	files.Continues = source != nil
	catalog.FillFrames(settings, m, offer, files.Images)
	files.Frames = frameCount(settings)
	catalog.FitDuration(settings, m, offer, &files)
	if aerr := checkInputs(m, offer, files); aerr != nil {
		return prepared{}, aerr, nil
	}
	if aerr := checkOfferInputs(offer, settings, inputs, nil); aerr != nil {
		return prepared{}, aerr, nil
	}
	// A voice run that speaks with a voice of the person's (one they keep, or
	// one cloned from a clip) gets no voice of the model's by default: the
	// providers refuse one beside it, and voiceOf refuses one the request
	// named.
	own := ownVoice(m, offer, req, inputs)
	if !isFree {
		named := map[string]bool{}
		for _, name := range voiceSettings {
			_, named[name] = settings[name]
		}
		fillDefaults(settings, offer, shapeOf(assetSizes(inputs)...))
		for _, name := range voiceSettings {
			if own && !named[name] {
				delete(settings, name)
			}
		}
	}
	if aerr := checkGIF(offer, settings); aerr != nil {
		return prepared{}, aerr, nil
	}
	if aerr := checkSpeech(m, offer, req.Prompt, settings, own); aerr != nil {
		return prepared{}, aerr, nil
	}
	p := prepared{m: m, offer: offer, inputs: inputs, source: source}
	p.n = jobs.New{
		UserID: user, Surface: jobs.Site, Offer: offer, Prompt: req.Prompt,
		Settings: settings, Free: isFree, Inputs: req.Inputs,
	}
	if req.Surface == string(jobs.MiniApp) {
		p.n.Surface = jobs.MiniApp
	}
	if aerr := a.voiceOf(r, user, req, m, offer, inputs, &p.n); aerr != nil {
		return prepared{}, aerr, nil
	}
	estimate := p.priceWith(settings)
	p.n.Estimate = &estimate
	return p, nil, nil
}

// accepted answers 202 with the job as it is now.
func (a *API) accepted(w http.ResponseWriter, r *http.Request, user, id int64, created bool) {
	st, err := a.data.State(r.Context(), user, id)
	switch {
	case errors.Is(err, ErrNotFound):
		// The job this key started was deleted since; the key starts no other.
		newError(http.StatusNotFound, codeNotFound, "the job this request started was deleted").write(w)
		return
	case err != nil:
		a.internal(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/jobs/"+strconv.FormatInt(id, 10))
	if !created {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	writeJSON(w, http.StatusAccepted, a.render(r.Context(), user, st, a.language(r.Context(), r, user)))
}

// refused answers a job the queue would not make, in the person's
// language where the answer has words to show.
func (a *API) refused(w http.ResponseWriter, r *http.Request, lang string, err error) {
	if e := a.refusal(err); e != nil {
		if e.code == codeVoiceConsent {
			e.with("consent_text", i18n.T(lang, "voice.consent"))
		}
		e.write(w)
		return
	}
	a.internal(w, r, err)
}

// refusal is the answer to a refusal of the queue or the allowance, or nil
// for an error that is not one.
func (a *API) refusal(err error) *apiError {
	var (
		limit  *free.LimitError
		closed *free.ClosedError
		notFr  *free.NotFreeError
	)
	switch {
	case errors.As(err, &limit):
		e := newError(http.StatusTooManyRequests, codeFreeLimit, limit.Error())
		e.retryAfter = limit.FreesAt.Sub(a.now())
		return e.with("kind", string(limit.Kind)).with("limit", limit.Limit).
			with("window_seconds", int64(limit.Window.Seconds())).with("frees_at", limit.FreesAt.UTC())
	case errors.As(err, &closed):
		e := newError(http.StatusServiceUnavailable, codeFreeClosed, "the free tier is closed for now").with("fuse", string(closed.Fuse))
		if !closed.Until.IsZero() {
			e.retryAfter = closed.Until.Sub(a.now())
			e.with("until", closed.Until.UTC())
		}
		return e
	case errors.As(err, &notFr):
		e := newError(http.StatusUnprocessableEntity, codeNotFree, notFr.Error()).with("reason", notFr.Reason)
		if notFr.Now != "" {
			e.with("model", notFr.Was).with("now", notFr.Now)
		}
		return e
	case errors.Is(err, jobs.ErrNoInput):
		return newError(http.StatusUnprocessableEntity, codeUnknownInput, "an input is not one of your files")
	case errors.Is(err, jobs.ErrNoConsent):
		// The wording in English; refused puts it in the person's language.
		return newError(http.StatusUnprocessableEntity, codeVoiceConsent, jobs.ErrNoConsent.Error()).
			with("consent_version", voices.ConsentVersion).with("consent_text", voices.ConsentText)
	case errors.Is(err, jobs.ErrNotLibraryVoice):
		return newError(http.StatusBadRequest, agentapi.ErrBadValue, jobs.ErrNotLibraryVoice.Error()).with("field", "voice")
	case errors.Is(err, jobs.ErrNoVoice):
		return newError(http.StatusNotFound, codeVoiceNotFound, "no such voice of yours at this model's provider, or it expired")
	}
	return nil
}

// notFree is the refusal of a free run on an offer the allowance does not
// run. When the offer's model was on it before, as a page opened before the
// change asks, it names that model and the one in its place, so the site
// says the model is no longer free rather than that the run is not (#64).
// The names come with it, since such a page has no entry for the new model.
func (a *API) notFree(ctx context.Context, m catalog.Model, offer string) *apiError {
	nf := free.NotOnAllowance(offer)
	e := a.refusal(nf)
	if nf.Now == "" {
		return e
	}
	e.with("model_name", siteName(m))
	if now, _, err := a.cfg.Store.Offer(ctx, catalog.OfferID(catalog.OpenRouter, nf.Now)); err == nil {
		e.with("now_name", siteName(now))
	}
	return e
}

// siteName is a model's name as the site writes it in a sentence: the
// family's name and the variant's label, or the model's own.
func siteName(m catalog.Model) string {
	if fam := m.Traits.Family; fam != nil && fam.Name != "" && fam.Label != "" {
		return fam.Name + " " + fam.Label
	}
	return m.Name
}

// fillFree puts the allowance's settings for a run that takes the given
// number of files into settings, where the run left them out.
func fillFree(settings map[string]any, plan free.Plan, inputs int) {
	for name, v := range plan.SettingsFor(inputs) {
		if cur, set := settings[name]; !set || cur == nil {
			settings[name] = v
		}
	}
}

// fillDefaults gives a run on the person's key framy's value of every
// setting it leaves out (catalog.Fill), so the run is what was priced: a
// GIF gets its frames, and a still goes without them. A free run takes its
// plan's settings and nothing else.
func fillDefaults(settings map[string]any, offer catalog.Offer, shape float64) {
	catalog.Fill(offer, settings, shape)
}

// shapeOf is the width over the height of the first file that has both,
// 0 when none does.
func shapeOf(sizes ...[2]int) float64 {
	for _, s := range sizes {
		if s[0] > 0 && s[1] > 0 {
			return float64(s[0]) / float64(s[1])
		}
	}
	return 0
}

func assetSizes(inputs []InputAsset) [][2]int {
	out := make([][2]int, len(inputs))
	for i, in := range inputs {
		out[i] = [2]int{in.Width, in.Height}
	}
	return out
}

// unseen reports whether a run on the person's key would start at a price
// they did not see: none came with it while framy has one to show, or the
// one that came is lower than the price would show now.
func unseen(e price.Estimate, shownUSD *float64, q fx.Quote, lang string) bool {
	if shownUSD == nil {
		return e.Kind != price.Unknown
	}
	return dearer(e, *shownUSD, q, lang)
}

// dearer reports whether the estimate would show a higher price than the one
// the person saw, in the currency it is shown in: a change too small to
// change the label is no change. An estimate of unknown kind has no figure
// to compare.
func dearer(e price.Estimate, shownUSD float64, q fx.Quote, lang string) bool {
	if e.Kind == price.Unknown || math.IsNaN(shownUSD) || shownUSD < 0 {
		return false
	}
	figure := e.USD
	if e.Kind == price.UpTo {
		figure = e.MaxUSD
	}
	if figure <= shownUSD {
		return false
	}
	return fx.Format(q.Convert(figure), q.Code, lang) != fx.Format(q.Convert(shownUSD), q.Code, lang)
}

// connections lists the person's connections; none without a KEK.
func (a *API) connections(r *http.Request, user int64) ([]keys.Connection, error) {
	if a.cfg.Keys == nil {
		return nil, nil
	}
	conns, err := a.cfg.Keys.List(r.Context(), user)
	if errors.Is(err, keys.ErrDisabled) {
		return nil, nil
	}
	return conns, err
}

// checkConnection says why a run on the person's own key cannot start: they
// have no connection to the provider, or the provider refused the key. The
// queue's adapter would fail the job as key later; this refuses it before it
// exists. A key that is merely short of billing, verification or credit
// still goes: that is how its status gets fixed.
func checkConnection(conns []keys.Connection, provider string) *apiError {
	for _, c := range conns {
		if c.Provider != provider {
			continue
		}
		if c.Status == keys.Invalid {
			return newError(http.StatusPaymentRequired, codeConnectionInvalid, "the key for this provider was refused by it; replace it").with("provider", provider)
		}
		return nil
	}
	return newError(http.StatusPaymentRequired, codeNoConnection, "connect a key for this provider, or run on the free allowance").with("provider", provider)
}

// checkConnectionFor checks the connection for provider and enforces plan or
// key capability gating for offers that require it (ElevenLabs Pro+ Image &
// Video Flows).
func checkConnectionFor(conns []keys.Connection, offer catalog.Offer) *apiError {
	if e := checkConnection(conns, offer.Provider); e != nil {
		return e
	}
	if catalog.NeedsImageVideo(offer.Provider, offer.Kind) && !keys.AllowsProvider(conns, offer.Provider, offer.Kind) {
		return newError(http.StatusUnprocessableEntity, codePaidPlanRequired,
			"ElevenLabs image and video models require a Pro plan or above with Image & Video access on your key").with("provider", offer.Provider)
	}
	return nil
}

// quote picks the currency of the price and the rate to show it with. The
// person's own choice comes first, then the country Cloudflare saw, but only
// when the request came through the trusted proxy: anyone else could send
// the header, then, and pick a currency for another person's price. Then
// the language, then USD (fx.Default). A currency with no rate saved yet
// (a first start) is shown in USD rather than not at all. user 0 is nobody
// signed in, who has no choice of their own.
func (a *API) quote(r *http.Request, user int64, lang string) (fx.Quote, error) {
	ctx := r.Context()
	var chosen string
	if user != 0 {
		var err error
		if chosen, err = a.cfg.Store.Currency(ctx, user); err != nil {
			return fx.Quote{}, err
		}
	}
	code := fx.Default(chosen, country(r), lang)
	q, err := a.cfg.Store.Quote(ctx, code, fx.Day(a.now()))
	if errors.Is(err, fx.ErrNoRate) {
		a.log.Warn("no rate saved; the price is shown in USD", "currency", code)
		return fx.Dollar, nil
	}
	return q, err
}

// country is the one Cloudflare saw the request come from, believed only
// through the trusted proxy; "" when there is none.
func country(r *http.Request) string {
	if !web.FromProxy(r) {
		return ""
	}
	return r.Header.Get("CF-IPCountry")
}

// priceRequest is the estimate's input. The first pictures are frames, as
// many as frame_images names, and the rest references, as the adapter sends
// them. The source video is the one the run continues, or else the first
// clip it takes; every clip's length counts where a model bills the clips.
func priceRequest(m catalog.Model, prompt string, settings map[string]any, inputs []InputAsset, continues *InputAsset) price.Request {
	req := price.Request{Settings: settings, Prompt: prompt}
	if continues != nil {
		req.Video = &price.Video{Seconds: continues.Seconds, Width: continues.Width, Height: continues.Height, FPS: continues.FPS}
		req.Clips = append(req.Clips, continues.Seconds)
	}
	frames := frameCount(settings)
	for _, in := range inputs {
		switch {
		case strings.HasPrefix(in.ContentType, "video/"):
			if req.Video == nil {
				req.Video = &price.Video{Seconds: in.Seconds, Width: in.Width, Height: in.Height, FPS: in.FPS}
			}
			req.Clips = append(req.Clips, in.Seconds)
		case strings.HasPrefix(in.ContentType, "audio/"):
			req.Sounds++
			req.AudioSecs = append(req.AudioSecs, in.Seconds)
		case !strings.HasPrefix(in.ContentType, "image/"):
		case req.Frames < frames:
			req.Frames++
		default:
			req.Images = append(req.Images, price.Image{Width: in.Width, Height: in.Height})
		}
	}
	return req
}

// checkLengths refuses a kept clip or sound whose length framy does not
// know: its limits cannot be checked, nor its price. Every clip kept since
// framy read lengths has one, and every sound; an older clip gets one by
// being cut (POST /api/videos).
func checkLengths(inputs []InputAsset) *apiError {
	for i, in := range inputs {
		if (strings.HasPrefix(in.ContentType, "video/") || strings.HasPrefix(in.ContentType, "audio/")) && in.Seconds <= 0 {
			return newError(http.StatusUnprocessableEntity, codeWrongInputs,
				fmt.Sprintf("the length of input %d is not known; cut it to the part to use first", i+1)).with("input", in.ID)
		}
	}
	return nil
}

// frameCount is how many frame types the frame_images setting names.
func frameCount(settings map[string]any) int {
	switch list := settings[framesSetting].(type) {
	case []string:
		return len(list)
	case []any:
		return len(list)
	}
	return 0
}

// framesSetting names which of a video's first pictures are frames.
const framesSetting = "frame_images"

// countOf counts a run's files by kind: the kept ones, then those still in
// the browser. Frames is left to the caller.
func countOf(settings map[string]any, inputs []InputAsset, files []fileMeta) catalog.Count {
	var c catalog.Count
	add := func(contentType string, seconds float64, bytes int64) {
		switch kind, _, _ := strings.Cut(contentType, "/"); kind {
		case "image":
			c.Images++
		case "video":
			c.Videos++
			c.VideoSecs = append(c.VideoSecs, seconds)
			c.VideoBytes = append(c.VideoBytes, bytes)
		case "audio":
			c.Audio++
			c.AudioSecs = append(c.AudioSecs, seconds)
			c.AudioBytes = append(c.AudioBytes, bytes)
		}
	}
	for _, in := range inputs {
		add(in.ContentType, in.Seconds, in.Bytes)
	}
	for _, f := range files {
		add(f.ContentType, f.Seconds, f.Bytes)
	}
	c.Frames = frameCount(settings)
	return c
}

// checkInputs refuses a run whose files the offer does not take, with what
// it takes.
func checkInputs(m catalog.Model, offer catalog.Offer, c catalog.Count) *apiError {
	in := catalog.InputsOf(m, offer)
	if err := in.Check(m.Kind, c); err != nil {
		return newError(http.StatusUnprocessableEntity, codeWrongInputs, err.Error()).with("inputs", in)
	}
	return nil
}

// checkOfferInputs enforces media-type and per-offer constraints that depend
// on the run's settings (SVG cannot be used as an input image; Aurora 2.0 at
// 2K caps audio at 14.375 s; LTX 2.5 Upscale caps frame count by resolution).
func checkOfferInputs(offer catalog.Offer, settings map[string]any, inputs []InputAsset, files []fileMeta) *apiError {
	for i, in := range inputs {
		if strings.EqualFold(in.ContentType, "image/svg+xml") {
			return newError(http.StatusUnprocessableEntity, codeWrongInputs,
				fmt.Sprintf("input %d is an SVG vector; providers only take raster images (PNG, JPEG, WebP)", i+1)).with("input", in.ID)
		}
	}
	for _, f := range files {
		if strings.EqualFold(f.ContentType, "image/svg+xml") {
			return newError(http.StatusUnprocessableEntity, codeWrongInputs,
				"SVG vectors cannot be used as an input; providers only take raster images (PNG, JPEG, WebP)")
		}
	}
	if offer.ID == "elevenlabs:creatify-aurora-2" && strings.EqualFold(fmt.Sprint(settings["resolution"]), "2K") {
		const aurora2KMaxSecs = 14.375
		for _, in := range inputs {
			if strings.HasPrefix(in.ContentType, "audio/") && in.Seconds > aurora2KMaxSecs {
				return newError(http.StatusUnprocessableEntity, codeWrongInputs,
					fmt.Sprintf("Aurora 2.0 at 2K takes audio up to 14.375 s, and the clip is %.1f s", in.Seconds))
			}
		}
		for _, f := range files {
			if strings.HasPrefix(f.ContentType, "audio/") && f.Seconds > aurora2KMaxSecs {
				return newError(http.StatusUnprocessableEntity, codeWrongInputs,
					fmt.Sprintf("Aurora 2.0 at 2K takes audio up to 14.375 s, and the clip is %.1f s", f.Seconds))
			}
		}
	}
	if offer.ID == "fal:lightricks/ltx-2.5/upscale" {
		res := strings.ToUpper(fmt.Sprint(settings["resolution"]))
		maxFrames := 2401
		switch res {
		case "4K":
			maxFrames = 601
		case "8K":
			maxFrames = 241
		}
		checkVideo := func(secs, fps float64) *apiError {
			if secs <= 0 {
				return nil
			}
			if fps <= 0 {
				fps = 24
			}
			if frames := int(secs*fps + 0.5); frames > maxFrames {
				label := res
				if label == "" {
					label = "1080p"
				}
				return newError(http.StatusUnprocessableEntity, codeWrongInputs,
					fmt.Sprintf("LTX 2.5 Upscale at %s takes at most %d frames, and this clip has about %d", label, maxFrames, frames))
			}
			return nil
		}
		for _, in := range inputs {
			if strings.HasPrefix(in.ContentType, "video/") {
				if err := checkVideo(in.Seconds, in.FPS); err != nil {
					return err
				}
			}
		}
		for _, f := range files {
			if strings.HasPrefix(f.ContentType, "video/") {
				if err := checkVideo(f.Seconds, f.FPS); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// checkSettings refuses a run that sets something the offer has no setting
// for, before a job exists: the adapter would refuse it anyway, after the
// job was made. A setting is one of the offer's parameters, or one of a
// route's on OpenRouter's Images API, where each upstream lists its own; a
// video also takes frame_images, which the adapter reads itself. A setting
// left empty is no setting, as for the adapters.
func checkSettings(m catalog.Model, offer catalog.Offer, settings map[string]any) *apiError {
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if settings[name] == nil || knownSetting(m, offer, name) {
			continue
		}
		return newError(http.StatusUnprocessableEntity, codeUnknownSetting,
			fmt.Sprintf("%s is not a setting of %s", name, offer.ID)).with("setting", name)
	}
	return nil
}

// checkGIF refuses a GIF whose frames OpenAI would not draw: a GIF is one
// sheet of its frames with the limits of one picture (catalog.CheckGIF).
// The site never sends one, since its composer keeps to the frame sizes
// whose sheet fits; whoever calls the API is told what to change, and the
// size they chose is not changed behind their back. It is a setting the
// model does not take with these frames, so the answer is unknown_setting
// naming size.
func checkGIF(offer catalog.Offer, settings map[string]any) *apiError {
	if err := catalog.CheckGIF(offer, settings); err != nil {
		return newError(http.StatusUnprocessableEntity, codeUnknownSetting, err.Error()).with("setting", "size")
	}
	return nil
}

// checkSpeech refuses a voice run before it is queued: a text longer than
// the offer takes (catalog.TextLimit), whose answer could not come within
// the request's time, and a setting the offer cannot go without that the run
// leaves out (catalog.Param.Required: Gemini's voice), which the worker
// would otherwise refuse after the job was made. A required setting is
// checked on any kind, though only voices have one. A run that speaks with a
// voice of the person's, one they keep or one cloned from a clip (own,
// ownVoice), needs none of the model's.
func checkSpeech(m catalog.Model, offer catalog.Offer, prompt string, settings map[string]any, own bool) *apiError {
	takesText := len(offer.InputModalities) == 0 || slices.Contains(offer.InputModalities, "text")
	if !takesText && strings.TrimSpace(prompt) != "" {
		// A voice tool (voice changer, isolator, dubbing) works on a clip and
		// reads no text: a prompt would be dropped without a word, and the
		// person would think it had been used.
		return newError(http.StatusUnprocessableEntity, codeBadRequest, offer.ID+" takes no text, only the files it works on").with("field", "prompt")
	}
	if takesText {
		if limit := catalog.TextLimit(m, offer); limit > 0 && utf8.RuneCountInString(prompt) > limit {
			return badRequest("prompt", fmt.Sprintf("%s takes a text of up to %d characters", offer.ID, limit)).with("limit", limit)
		}
		if _, takes := offer.Params[catalog.SecondVoiceParam]; takes {
			if v, set := settings[catalog.SecondVoiceParam]; set && v != nil && v != "" {
				if err := gemini.Dialogue(prompt); err != nil {
					return badRequest("prompt", "with a second voice the text is a dialogue of two speakers: "+err.Error())
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(offer.Params)) {
		// A run with a voice of the person's needs no voice of the model's.
		if !offer.Params[name].Required || own && slices.Contains(voiceSettings, name) {
			continue
		}
		if v, set := settings[name]; !set || v == nil || v == "" {
			return badRequest("settings."+name, fmt.Sprintf("%s needs %s: the model has none of its own", offer.ID, name)).with("setting", name)
		}
	}
	return nil
}

func knownSetting(m catalog.Model, offer catalog.Offer, name string) bool {
	if _, ok := offer.Params[name]; ok {
		return true
	}
	if m.Kind == catalog.Video && name == framesSetting {
		return true
	}
	if name == catalog.LanguageParam && catalog.TakesLanguage(m, offer) {
		return true
	}
	for _, r := range offer.Routes {
		if _, ok := r.Params[name]; ok {
			return true
		}
	}
	return false
}

// decode reads and checks the body of a create request.
func decode(r *http.Request) (createRequest, *apiError) {
	var req createRequest
	if e := readJSON(r, &req); e != nil {
		return req, e
	}
	return req, checkCreate("", req)
}

// readJSON reads the body, one JSON object of known fields, into v.
func readJSON(r *http.Request, v any) *apiError {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return newError(http.StatusRequestEntityTooLarge, codeTooLarge, "the request is too big")
		}
		return badRequest("", "the body must be a JSON object: "+jsonProblem(err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badRequest("", "the body must be one JSON object")
	}
	return nil
}

// checkCreate checks a run as POST /api/jobs takes it; prefix goes before
// the field a refusal names.
func checkCreate(prefix string, req createRequest) *apiError {
	switch {
	case req.Offer == "":
		return badRequest(prefix+"offer", "offer is needed")
	case req.Pay != payFree && req.Pay != payKey:
		return badRequest(prefix+"pay", `pay must be "free" or "key"`)
	case req.Surface != "" && req.Surface != string(jobs.Site) && req.Surface != string(jobs.MiniApp):
		return badRequest(prefix+"surface", `surface must be "site" or "mini_app"`)
	case req.ShownUSD != nil && (math.IsNaN(*req.ShownUSD) || *req.ShownUSD < 0):
		return badRequest(prefix+"shown_usd", "shown_usd is the price shown, in dollars")
	case req.Continues < 0:
		return badRequest(prefix+"continues", "continues is the id of a job of yours")
	}
	if e := checkRun(prefix, req.Prompt, req.Settings, req.Inputs); e != nil {
		return e
	}
	if strings.TrimSpace(req.Prompt) == "" && len(req.Inputs) == 0 {
		return badRequest(prefix+"prompt", "send a prompt or an input file")
	}
	// A key pasted into the prompt would go to the model's provider, into
	// the job and into every caption of it; the person meant the settings.
	// A quote is not refused: it reaches no provider, and the price shows
	// while the person types.
	if provider, ok := keys.KeyIn(req.Prompt); ok {
		return keyIn(prefix+"prompt", "the prompt", provider)
	}
	// The same for a setting typed in words, such as what a video should
	// leave out: it goes to the provider and into the job just as the prompt.
	for _, name := range slices.Sorted(maps.Keys(req.Settings)) {
		if v, ok := req.Settings[name].(string); ok {
			if provider, ok := keys.KeyIn(v); ok {
				return keyIn(prefix+"settings."+name, "a setting", provider)
			}
		}
	}
	return nil
}

func keyIn(field, where, provider string) *apiError {
	e := newError(http.StatusUnprocessableEntity, codeKeyInPrompt, where+" holds what looks like a provider key: keys go in the settings").with("field", field)
	if provider != "" {
		e.with("provider", provider)
	}
	return e
}

// checkRun checks the prompt, the settings and the inputs of a run, for a
// job or a quote; prefix goes before the field a refusal names.
func checkRun(prefix, prompt string, settings map[string]any, inputs []int64) *apiError {
	switch {
	case !utf8.ValidString(prompt) || strings.ContainsRune(prompt, 0):
		return badRequest(prefix+"prompt", "prompt must be text")
	case utf8.RuneCountInString(prompt) > maxPrompt:
		return badRequest(prefix+"prompt", fmt.Sprintf("prompt is over %d characters", maxPrompt))
	case len(inputs) > maxInputs:
		return badRequest(prefix+"inputs", fmt.Sprintf("at most %d input files", maxInputs))
	case len(settings) > maxSettings:
		return badRequest(prefix+"settings", fmt.Sprintf("at most %d settings", maxSettings))
	}
	for _, id := range inputs {
		if id <= 0 {
			return badRequest(prefix+"inputs", "inputs are ids of your files")
		}
	}
	for name, v := range settings {
		if name == "" || len(name) > maxSetting || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
			return badRequest(prefix+"settings", "a setting has no usable name")
		}
		if continuationSetting[name] {
			// framy fills it from a job of the person's own, so nobody can
			// point a run at another person's video at the provider.
			return badRequest(prefix+"settings."+name, "say which job of yours the run continues with continues")
		}
		switch v := v.(type) {
		case nil, bool, float64:
		case string:
			if len(v) > maxSetting || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				return badRequest(prefix+"settings."+name, "a setting's text is too long or not text")
			}
		case []any:
			// A list setting, such as frame_images: a few short words.
			if len(v) > maxListSetting {
				return badRequest(prefix+"settings."+name, "a list setting is too long")
			}
			for _, x := range v {
				if t, ok := x.(string); !ok || len(t) > maxSetting || !utf8.ValidString(t) || strings.ContainsRune(t, 0) {
					return badRequest(prefix+"settings."+name, "a list setting holds short texts")
				}
			}
		default:
			return badRequest(prefix+"settings."+name, "a setting is a string, a number, a boolean, a list of texts or null")
		}
	}
	return nil
}

// jsonProblem names what is wrong with a body without echoing it.
func jsonProblem(err error) string {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "it is empty"
	case errors.As(err, &syn), errors.Is(err, io.ErrUnexpectedEOF):
		return "it is not valid JSON"
	case errors.As(err, &typ):
		return "field " + typ.Field + " has the wrong type"
	case strings.HasPrefix(err.Error(), "json: unknown field"):
		return strings.TrimPrefix(err.Error(), "json: ")
	}
	return "it could not be read"
}
