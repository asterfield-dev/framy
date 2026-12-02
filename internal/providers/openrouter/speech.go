// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// DefaultMaxSpeech bounds a voice, held in memory while it is copied to R2,
// as a video is: four speech workers then hold 512 MiB at most. The longest
// a model reads, 40,000 characters of ElevenLabs Flash, is about 45 minutes,
// some 45 MB of MP3; ten minutes of HeyGen's 44.1 kHz PCM is 53 MB.
const DefaultMaxSpeech = 128 << 20

// DefaultCostWait is how long a voice's charge is asked for after the sound
// came. OpenRouter writes a generation's record after the request, and does
// not say how soon (its usage accounting guide); a record that has not come
// by then leaves the estimate standing.
const DefaultCostWait = 20 * time.Second

// costTry bounds one GET /generation, and costPauses are the waits between
// them, the last one repeated until DefaultCostWait is spent.
const costTry = 10 * time.Second

var costPauses = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

// languageKey is framy's setting of the language a voice reads in. It is no
// field of the speech API: a model takes it from the words, from the voice,
// or from its upstream's own option (languageOptions).
const languageKey = "language"

// formatKey is the speech API's response_format.
const formatKey = "response_format"

// speechReserved are the fields framy fills itself, or does not send yet:
// input_references is voice cloning (#114), and output_delivery would turn
// the sound into a link framy does not fetch.
var speechReserved = map[string]bool{
	"model": true, "input": true, "provider": true, "input_references": true, "output_delivery": true,
	"user": true, "stream": true, "session_id": true, "trace": true,
}

// languageOptions are the upstreams whose voice models take the language as
// an option of their own (provider.options.<upstream>.<field>), and the
// field, from OpenRouter's text to speech guide (2 December 2026). Every
// other upstream hears the language in the words or the voice, and the
// setting is not sent there.
var languageOptions = map[string]string{
	"elevenlabs": "language_code",
	"heygen":     "language",
	"speechify":  "language",
	"xai":        "language",
	"assemblyai": "language",
}

// pcmRates are the sample rates of the upstreams whose raw PCM framy can
// put in a WAV, as OpenRouter's guide gives them (2 December 2026): HeyGen
// makes PCM alone, at 44.1 kHz; Azure's MAI-Voice at 24 kHz. Both are mono
// and 16-bit little-endian, as the API reference says of audio/pcm. A raw
// PCM framy cannot name the rate of would be a file no browser plays, so a
// run that could answer only with one is refused before it is paid.
var pcmRates = map[string]int{
	"heygen": 44100,
	"azure":  24000,
}

// language is a BCP 47 tag, as the upstreams' options take it.
var language = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)

// generationID is OpenRouter's id of a generation, as GET /generation takes
// it.
var generationID = regexp.MustCompile(`^gen-[0-9A-Za-z-]{1,124}$`)

// upstreamOf is the upstream of a speech route's slug: "assemblyai" of
// "assemblyai/eu-north-1". Provider options are keyed by it.
func upstreamOf(slug string) string {
	up, _, _ := strings.Cut(slug, "/")
	return up
}

// speechCall is a voice request ready to go: its body, and how to read the
// answer.
type speechCall struct {
	body map[string]any
	// format is what was asked for, and pcmRate the sample rate of a raw
	// PCM answer, which framy puts in a WAV.
	format  string
	pcmRate int
	// free: the run goes to the model's free variant.
	free bool
}

// speechRequest builds the body of POST /audio/speech. As for an image,
// what framy can tell is wrong refuses the run before it is paid: a setting
// no route of the model takes, a format no route makes.
//
// The format is MP3 where the model makes it, then WAV (Gemini makes only
// WAV and raw PCM), and raw PCM only where the rate is known, which framy
// puts in a WAV: a stored voice plays in a browser. A "pcm" setting asks
// for the sound uncompressed, so it gets WAV too.
//
// The text goes as input; voice, speed, instructions and any setting the
// routes list go as fields of the same name; the language goes to the
// options of the routes whose upstream takes it, and nowhere else.
// References (input_references, #114) are not sent yet.
func speechRequest(j jobs.Job, now time.Time) (speechCall, error) {
	of := j.Offer
	if of.ProviderModelID == "" {
		return speechCall{}, refused("the offer %s has no model id", j.OfferID)
	}
	if strings.TrimSpace(j.Prompt) == "" {
		return speechCall{}, refused("the text is empty")
	}
	if len(j.Inputs) > 0 {
		return speechCall{}, refused("framy does not send reference sounds to a voice model yet")
	}
	fields := map[string]any{}
	var lang, asked string
	for name, v := range j.Settings {
		if v == nil {
			continue
		}
		switch {
		case speechReserved[name]:
			return speechCall{}, refused("%s is not a setting", name)
		case name == languageKey:
			s, ok := v.(string)
			if !ok || !language.MatchString(s) {
				return speechCall{}, refused("the language %v is not a language tag", v)
			}
			lang = s
			continue
		case name == formatKey:
			s, ok := v.(string)
			if !ok {
				return speechCall{}, refused("the format %v is not a format", v)
			}
			asked = s
			continue
		case name == "instructions":
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				continue
			}
		}
		fields[name] = normalize(name, v)
	}

	routes, err := routesFor(of, fields, 0)
	if err != nil {
		return speechCall{}, err
	}
	call := speechCall{}
	call.format, routes, call.pcmRate, err = speechFormat(of.ID, asked, routes)
	if err != nil {
		return speechCall{}, err
	}
	fields[formatKey] = call.format

	model, only := of.ProviderModelID, routes
	if r, ok := freeVoice(routes, now); ok {
		// The estimate showed the run free: it goes to the free id, on the
		// one upstream that serves it.
		model, only, call.free = r.Free.Model, []catalog.Route{r}, true
	}
	body := map[string]any{"model": model, "input": j.Prompt}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		body[name] = fields[name]
	}
	// OpenRouter tries the cheapest route first, as the estimate assumes.
	prefs := map[string]any{"sort": "price"}
	if call.free || len(only) < len(of.Routes) {
		slugs := make([]string, len(only))
		for i, r := range only {
			slugs[i] = r.Provider
		}
		prefs["only"] = slugs
	}
	if lang != "" {
		options := map[string]map[string]any{}
		for _, r := range only {
			if field, ok := languageOptions[upstreamOf(r.Provider)]; ok {
				options[upstreamOf(r.Provider)] = map[string]any{field: lang}
			}
		}
		if len(options) > 0 {
			prefs["options"] = options
		}
	}
	body["provider"] = prefs
	body["user"] = jobs.SafetyID(j.UserID)
	call.body = body
	return call, nil
}

// speechFormat picks what the voice comes as, and keeps the routes that
// make it.
func speechFormat(offer, asked string, routes []catalog.Route) (string, []catalog.Route, int, error) {
	makes := func(format string) []catalog.Route {
		var out []catalog.Route
		for _, r := range routes {
			p, listed := r.Params[formatKey]
			if listed && accepts(formatKey, p, format) {
				out = append(out, r)
			}
		}
		return out
	}
	// pcm keeps the routes whose rate framy knows, all at the first one's.
	pcm := func() ([]catalog.Route, int) {
		rate := 0
		var out []catalog.Route
		for _, r := range makes("pcm") {
			hz, ok := pcmRates[upstreamOf(r.Provider)]
			if !ok || (rate != 0 && hz != rate) {
				continue
			}
			rate = hz
			out = append(out, r)
		}
		return out, rate
	}
	order := []string{"mp3", "wav", "pcm"}
	switch asked {
	case "":
	case "mp3":
		order = []string{"mp3"}
	case "wav", "pcm":
		order = []string{"wav", "pcm"}
	default:
		return "", nil, 0, refused("framy does not keep a voice as %q", asked)
	}
	for _, format := range order {
		if format == "pcm" {
			if kept, rate := pcm(); len(kept) > 0 {
				return format, kept, rate, nil
			}
			continue
		}
		if kept := makes(format); len(kept) > 0 {
			return format, kept, 0, nil
		}
	}
	if asked != "" {
		return "", nil, 0, refused("no route of %s makes the voice as %s", offer, asked)
	}
	return "", nil, 0, refused("no route of %s makes a voice framy can keep: MP3, WAV, or raw PCM at a known rate", offer)
}

// freeVoice is the route whose free variant takes the run, by the estimate's
// rule (price.FreeRoute, which takes a voice from words alone), among the
// routes that take its settings.
func freeVoice(routes []catalog.Route, now time.Time) (catalog.Route, bool) {
	for _, r := range routes {
		if r.Free.Live(now) {
			return r, true
		}
	}
	return catalog.Route{}, false
}

// submitSpeech reads a voice. OpenRouter answers with the sound itself and
// its generation's id (X-Generation-Id), which the queue keeps as the job's
// provider id; the charge is read from GET /generation by that id.
func (p *Provider) submitSpeech(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	call, err := speechRequest(j, time.Now())
	if err != nil {
		return jobs.Submission{}, err
	}
	if !call.free && j.Free && j.EstimateUSD != nil && *j.EstimateUSD <= 0 {
		// A free run priced at nothing was meant for a free variant that is
		// gone now; on the paid route framy would pay for it unseen.
		return jobs.Submission{}, &jobs.Error{Class: jobs.Invalid, Err: fmt.Errorf("the free variant of %s does not take this run any more", j.OfferID)}
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	raw, err := json.Marshal(call.body)
	if err != nil {
		return jobs.Submission{}, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	req, err := p.newRequest(ctx, key, http.MethodPost, p.cfg.Base+"/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return jobs.Submission{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/*, application/json;q=0.5")
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		return jobs.Submission{}, transportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return jobs.Submission{}, statusError(resp.StatusCode, resp.Header, data)
	}

	sub := jobs.Submission{}
	if id := strings.TrimSpace(resp.Header.Get("X-Generation-Id")); generationID.MatchString(id) {
		sub.ProviderJobID = id
	}
	res, err := p.readSpeech(ctx, resp, call)
	var pe *jobs.Error
	switch {
	case err == nil:
		sub.Outcome = &jobs.Outcome{Results: []jobs.Result{res}}
	case errors.As(err, &pe):
		// The provider took the request, and the voice is likely paid
		// whatever came of the answer: the run ends with the error and what
		// it cost.
		sub.Outcome = &jobs.Outcome{Err: pe}
	default:
		// The deadline or a stop: the queue reads the context.
		return jobs.Submission{}, err
	}
	if sub.ProviderJobID != "" {
		sub.Outcome.CostUSD = p.generationCost(ctx, key, sub.ProviderJobID)
	}
	return sub, nil
}

// readSpeech reads the sound of a 200. Anything that breaks off after the
// answer began was likely paid, so it is not sent again.
func (p *Provider) readSpeech(ctx context.Context, resp *http.Response, call speechCall) (jobs.Result, error) {
	limit := p.cfg.MaxSpeech
	contentType, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if contentType == "application/json" || strings.HasPrefix(contentType, "text/") {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var env struct {
			Error *errorBody `json:"error"`
		}
		if json.Unmarshal(data, &env) == nil && env.Error != nil {
			return jobs.Result{}, bodyError(env.Error)
		}
		return jobs.Result{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("openrouter answered the voice with %s, not a sound; the run may have been paid", contentType)}
	}
	if resp.ContentLength > limit {
		return jobs.Result{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("the voice is larger than %d MiB, which framy keeps in memory while it copies it", limit>>20)}
	}
	var buf bytes.Buffer
	if resp.ContentLength > 0 {
		buf.Grow(int(resp.ContentLength))
	}
	if _, err := buf.ReadFrom(io.LimitReader(resp.Body, limit+1)); err != nil {
		return jobs.Result{}, readError(ctx, err)
	}
	switch {
	case int64(buf.Len()) > limit:
		return jobs.Result{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("the voice is larger than %d MiB, which framy keeps in memory while it copies it", limit>>20)}
	case buf.Len() == 0:
		return jobs.Result{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("openrouter answered the voice with no sound")}
	}
	data := buf.Bytes()
	if call.format == "pcm" && !bytes.HasPrefix(data, []byte("RIFF")) {
		rate := call.pcmRate
		if hz, err := strconv.Atoi(params["rate"]); err == nil && hz > 0 {
			rate = hz
		}
		return jobs.Result{ContentType: "audio/wav", Data: wav(data, rate)}, nil
	}
	if contentType == "audio/pcm" || contentType == "" {
		// What was asked for, named by its format; storage reads the bytes.
		contentType = map[string]string{"mp3": "audio/mpeg", "wav": "audio/wav"}[call.format]
	}
	return jobs.Result{ContentType: contentType, Data: data}, nil
}

// wav puts raw PCM, mono and 16-bit little-endian, in a WAV of the given
// sample rate: a 44-byte RIFF header in front of the samples. A trailing odd
// byte is no whole sample and is left out.
func wav(pcm []byte, rate int) []byte {
	pcm = pcm[:len(pcm)&^1]
	const channels, bits = 1, 16
	out := make([]byte, 44, 44+len(pcm))
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+len(pcm)))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], channels)
	binary.LittleEndian.PutUint32(out[24:], uint32(rate))
	binary.LittleEndian.PutUint32(out[28:], uint32(rate*channels*bits/8))
	binary.LittleEndian.PutUint16(out[32:], channels*bits/8)
	binary.LittleEndian.PutUint16(out[34:], bits)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(len(pcm)))
	return append(out, pcm...)
}

// generation is the part of GET /generation framy reads: what the run was
// charged, as the usage of an image is read (usage.total).
type generation struct {
	Data *struct {
		TotalCost *float64 `json:"total_cost"`
		BYOK      bool     `json:"is_byok"`
		Upstream  *float64 `json:"upstream_inference_cost"`
	} `json:"data"`
}

// generationCost reads what a voice cost, with the key that paid for it.
// The record may come a moment after the sound, so a 404, a 429, a 5xx or
// a failed call is asked again, within CostWait. Nothing it meets fails the
// run, which is made and paid: without an answer the cost is nil, and the
// job keeps its estimate, labelled as one.
func (p *Provider) generationCost(ctx context.Context, key, id string) *float64 {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.CostWait)
	defer cancel()
	link := p.cfg.Base + "/generation?id=" + url.QueryEscape(id)
	for try := 0; ; try++ {
		cost, again := p.askCost(ctx, key, link)
		if cost != nil || !again {
			return cost
		}
		pauses := p.cfg.costPauses
		pause := pauses[min(try, len(pauses)-1)]
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

// askCost asks once. again says whether asking later may answer.
func (p *Provider) askCost(ctx context.Context, key, link string) (cost *float64, again bool) {
	ctx, cancel := context.WithTimeout(ctx, costTry)
	defer cancel()
	req, err := p.newRequest(ctx, key, http.MethodGet, link, nil)
	if err != nil {
		return nil, false
	}
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		// A call that failed or took too long: the loop asks again while
		// CostWait lasts.
		return nil, true
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return nil, true
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
		return nil, true
	case resp.StatusCode != http.StatusOK:
		// The key may not read it (401, 403): asking again changes nothing.
		return nil, false
	}
	var g generation
	if json.Unmarshal(data, &g) != nil || g.Data == nil || g.Data.TotalCost == nil {
		// Not written in full yet.
		return nil, true
	}
	u := usage{Cost: g.Data.TotalCost, BYOK: g.Data.BYOK}
	if g.Data.Upstream != nil {
		u.CostDetails = &struct {
			Upstream *float64 `json:"upstream_inference_cost"`
		}{g.Data.Upstream}
	}
	return u.total(), false
}

// pollSpeech is asked only when the sound came and could not be kept: the
// queue asks the provider again for a run it holds. OpenRouter keeps no
// voice it streamed, so there is nothing to fetch, and the run ends as one
// made and not kept. Its charge was written down before the copy.
func (p *Provider) pollSpeech(context.Context, jobs.Job) (jobs.Outcome, error) {
	return jobs.Outcome{}, &jobs.Error{Class: jobs.Storage, Err: errors.New("the voice could not be kept, and OpenRouter keeps no copy of it to fetch again")}
}
