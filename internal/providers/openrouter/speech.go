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
	"sync"
	"time"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/metrics"
)

// DefaultMaxSpeech bounds a voice, held in memory while it is copied to R2,
// as a video is: four speech workers then hold 512 MiB at most. The longest
// a model reads, 40,000 characters of ElevenLabs Flash, is about 45 minutes,
// some 45 MB of MP3; ten minutes of HeyGen's 44.1 kHz PCM is 53 MB.
const DefaultMaxSpeech = 128 << 20

// DefaultCostWait is how long a voice's charge is asked for after the sound
// came, the time the queue gives a voice's call after its request
// (jobs.SpeechCostWait). OpenRouter writes a generation's record after the
// request, and does not say how soon (its usage accounting guide); a record
// that has not come by then leaves the estimate standing.
const DefaultCostWait = jobs.SpeechCostWait

// stopCostWait bounds the ask for a voice's charge once a stop has cut its
// call: the queue's stop gives a run cut short 10 s to return
// (queueHardStop in cmd/framy), and the ending has to be written in them.
const stopCostWait = 5 * time.Second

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

// secondVoiceKey is framy's voice of a dialogue's second speaker. It is no
// field of the speech API: a run with it sends input as a list of turns,
// each with its voice (dialogue), on the routes whose text input takes turns
// (the catalog lists the setting on those only).
const secondVoiceKey = catalog.SecondVoiceParam

// speechReserved are the fields framy fills itself, or does not send:
// input_references are the run's files (references), and output_delivery
// would turn the sound into a link framy does not fetch.
var speechReserved = map[string]bool{
	"model": true, "input": true, "provider": true, "input_references": true, "output_delivery": true,
	"user": true, "stream": true, "session_id": true, "trace": true,
}

// languageOption is how an upstream takes the language: the field of its
// provider options, and whether it takes the primary subtag alone ("pt" of
// "pt-BR") rather than the whole tag.
type languageOption struct {
	field   string
	primary bool
}

// languageOptions are the upstreams whose voice models take the language as
// an option of their own (provider.options.<upstream>.<field>), and the
// field, from OpenRouter's text to speech guide (2 December 2026).
// ElevenLabs takes an ISO 639 code, HeyGen and AssemblyAI a language and
// not a region, so they get the primary subtag in lower case; xAI and
// Speechify take a BCP 47 tag with its region. Every other upstream hears
// the language in the words or the voice, and the setting is not sent
// there.
var languageOptions = map[string]languageOption{
	"elevenlabs": {field: "language_code", primary: true},
	"heygen":     {field: "language", primary: true},
	"assemblyai": {field: "language", primary: true},
	"speechify":  {field: "language"},
	"xai":        {field: "language"},
}

// value is the language as the upstream takes it.
func (o languageOption) value(tag string) string {
	if !o.primary {
		return tag
	}
	primary, _, _ := strings.Cut(tag, "-")
	return strings.ToLower(primary)
}

// pcmRates are the sample rates of the upstreams whose raw PCM framy can
// put in a WAV, as OpenRouter's guide gives them (2 December 2026): HeyGen
// makes PCM alone, at 44.1 kHz; Azure's MAI-Voice at 24 kHz. All are mono
// and 16-bit little-endian, as the API reference says of audio/pcm. A raw
// PCM framy cannot name the rate of would be a file no browser plays, so a
// run that could answer only with one is refused before it is paid.
// Gemini is asked for WAV; its rate, 24 kHz in Google's own docs, puts a
// header on a WAV that comes without one.
var pcmRates = map[string]int{
	"heygen":           44100,
	"azure":            24000,
	"google-ai-studio": 24000,
	"google-vertex":    24000,
}

// rawTypes are the types a sound without a container comes as: framy puts
// it in a WAV where it asked for WAV or raw PCM.
var rawTypes = map[string]bool{
	"": true, "audio/pcm": true, "audio/l16": true, "audio/wav": true, "audio/x-wav": true,
	"audio/wave": true, "audio/vnd.wave": true, "application/octet-stream": true,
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
	// PCM answer, which framy puts in a WAV: one asked for as PCM, or one
	// that came where a WAV was asked for without its header. 0 where the
	// routes kept do not share one rate framy knows.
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
// options of the routes whose upstream takes it, and nowhere else. The
// run's files go as input_references (references): the sounds the voice is
// cloned from, and a picture.
func speechRequest(j jobs.Job, now time.Time) (speechCall, error) {
	of := j.Offer
	if of.ProviderModelID == "" {
		return speechCall{}, refused("the offer %s has no model id", j.OfferID)
	}
	if strings.TrimSpace(j.Prompt) == "" {
		return speechCall{}, refused("the text is empty")
	}
	if err := jobs.CheckVoice(j); err != nil {
		return speechCall{}, err
	}
	if j.Voice != nil {
		return speechCall{}, refused("OpenRouter keeps no voice of the person's; a voice is cloned from a clip sent with the run")
	}
	refs, sounds, pictures, err := references(of, j.Inputs, j.Prompt)
	if err != nil {
		return speechCall{}, err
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

	if name, v := catalog.RefusedText(of, fields); name != "" {
		return speechCall{}, refused("%s does not take the %s %q", of.ModelID, name, v)
	}
	if len(refs) > 0 && fields["voice"] != nil {
		// HeyGen, Qwen3-TTS and Seed Audio refuse a voice beside a
		// reference (OpenRouter's speech list: references excluded): the
		// clip is the voice.
		return speechCall{}, refused("a run that sends a clip or a picture of the voice names no voice besides")
	}

	model, only := of.ProviderModelID, routes
	voice, _ := fields["voice"].(string)
	if r, ok := freeVoice(routes, now, sounds, pictures, voice); ok {
		// The estimate showed the run free: it goes to the free id, on the
		// one upstream that serves it.
		model, only, call.free = r.Free.Model, []catalog.Route{r}, true
	}
	body := map[string]any{"model": model, "input": j.Prompt}
	if second, _ := fields[secondVoiceKey].(string); second != "" {
		input, err := dialogue(j.Prompt, voice, second, len(refs) > 0)
		if err != nil {
			return speechCall{}, err
		}
		body["input"] = input
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if name != secondVoiceKey {
			body[name] = fields[name]
		}
	}
	if len(refs) > 0 {
		body["input_references"] = refs
	}
	// OpenRouter tries the cheapest route first, as the estimate assumes.
	prefs := map[string]any{"sort": "price"}
	if call.free || len(only) < len(of.Routes) || anyPinned(only) {
		slugs := make([]string, len(only))
		for i, r := range only {
			slugs[i] = r.Provider
		}
		prefs["only"] = slugs
	}
	if lang != "" {
		options := map[string]map[string]any{}
		for _, r := range only {
			if o, ok := languageOptions[upstreamOf(r.Provider)]; ok {
				options[upstreamOf(r.Provider)] = map[string]any{o.field: o.value(lang)}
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
	// rate is the one rate framy knows of every route kept, or 0.
	rate := func(kept []catalog.Route) int {
		hz := 0
		for _, r := range kept {
			r := pcmRates[upstreamOf(r.Provider)]
			if r == 0 || (hz != 0 && r != hz) {
				return 0
			}
			hz = r
		}
		return hz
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
			return format, kept, rate(kept), nil
		}
	}
	if asked != "" {
		return "", nil, 0, refused("no route of %s makes the voice as %s", offer, asked)
	}
	return "", nil, 0, refused("no route of %s makes a voice framy can keep: MP3, WAV, or raw PCM at a known rate", offer)
}

// anyPinned reports whether the overlay pinned any of these routes to a
// subset of OpenRouter's upstreams, so provider.only must still be sent even
// though the dropped routes are no longer in of.Routes.
func anyPinned(routes []catalog.Route) bool {
	for _, r := range routes {
		if r.Pinned {
			return true
		}
	}
	return false
}

// freeVoice is the route whose free variant takes the run, by the estimate's
// rule (price.FreeRoute): one whose variant takes the run's sounds, pictures
// and voice, among the routes that take its settings.
func freeVoice(routes []catalog.Route, now time.Time, sounds, pictures int, voice string) (catalog.Route, bool) {
	for _, r := range routes {
		if r.Free.Live(now) && r.Free.TakesVoice(voice) &&
			(sounds == 0 || slices.Contains(r.Free.Inputs, "audio")) &&
			(pictures == 0 || slices.Contains(r.Free.Inputs, "image")) {
			return r, true
		}
	}
	return catalog.Route{}, false
}

// Limits of input_references, OpenRouter's (its text to speech guide, read
// 2 December 2026): one to three sounds and one picture, a link up to 2,048
// characters, which OpenRouter downloads and hands on as bytes. The model's
// own limits (how many, how long) are the overlay's, checked before the job
// is made (catalog.InputsOf).
const (
	maxReferenceSounds   = 3
	maxReferencePictures = 1
	maxReferenceLink     = 2048
)

// audioPlaceholder is how a text names a clip of Seed Audio's: @Audio1 to
// @Audio3.
var audioPlaceholder = regexp.MustCompile(`@Audio([0-9]+)`)

// referenceFormats are the formats of the sounds framy keeps (MP3 as it
// came, any other as a WAV: internal/media), by media type.
var referenceFormats = map[string]string{"audio/mpeg": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav"}

// references are a voice run's files as input_references, in the order the
// job takes them: the sounds the voice is cloned from, which Seed Audio
// numbers @Audio1 to @Audio3 in the text by that order, then a picture
// (HeyGen's scene, or Seed Audio's voice from a picture). Each goes as its
// presigned link, which OpenRouter fetches, or as the data URL a test
// makes. What OpenRouter or the model would refuse is refused here: a kind
// of file the model does not take, more than OpenRouter takes, a sound of a
// format framy does not keep, and with several clips a text that leaves one
// unnamed or names one that is not sent (Seed Audio's 400).
func references(of catalog.Offer, inputs []jobs.Input, text string) (refs []map[string]any, sounds, pictures int, err error) {
	takes := func(kind string) bool { return slices.Contains(of.InputModalities, kind) }
	var images []map[string]any
	for i, in := range inputs {
		link := map[string]any{}
		switch {
		case strings.HasPrefix(in.URL, "data:"):
			link["data"] = in.URL
		case len(in.URL) > maxReferenceLink || !strings.HasPrefix(in.URL, "https://") && !strings.HasPrefix(in.URL, "http://"):
			return nil, 0, 0, refused("input %d has no link OpenRouter can fetch", i+1)
		default:
			link["url"] = in.URL
		}
		switch kind, _, _ := strings.Cut(in.ContentType, "/"); kind {
		case "audio":
			if !takes("audio") {
				return nil, 0, 0, refused("%s clones no voice from a clip", of.ID)
			}
			format, ok := referenceFormats[in.ContentType]
			if !ok {
				return nil, 0, 0, refused("input %d is a sound of %s, and a clip goes as MP3 or WAV", i+1, in.ContentType)
			}
			link["format"] = format
			refs = append(refs, map[string]any{"type": "input_audio", "input_audio": link})
			sounds++
		case "image":
			if !takes("image") {
				return nil, 0, 0, refused("%s takes no picture", of.ID)
			}
			// image_url takes a link or a data URL, under url.
			u, _ := link["url"].(string)
			if d, ok := link["data"].(string); ok {
				u = d
			}
			images = append(images, map[string]any{"type": "image_url", "image_url": map[string]any{"url": u}})
			pictures++
		default:
			return nil, 0, 0, refused("input %d is a %s, and a voice takes sounds and a picture", i+1, in.ContentType)
		}
	}
	switch {
	case sounds > maxReferenceSounds:
		return nil, 0, 0, refused("OpenRouter takes at most %d clips of a voice, and the run has %d", maxReferenceSounds, sounds)
	case pictures > maxReferencePictures:
		return nil, 0, 0, refused("OpenRouter takes at most %d picture beside a voice, and the run has %d", maxReferencePictures, pictures)
	}
	if sounds > 1 {
		named := map[int]bool{}
		for _, m := range audioPlaceholder.FindAllStringSubmatch(text, -1) {
			n, _ := strconv.Atoi(m[1])
			if n < 1 || n > sounds {
				return nil, 0, 0, refused("the text names %s, and the run sends %d clips", m[0], sounds)
			}
			named[n] = true
		}
		for n := 1; n <= sounds; n++ {
			if !named[n] {
				return nil, 0, 0, refused("with several clips the text names each where its voice speaks, and @Audio%d is not named", n)
			}
		}
	}
	return append(refs, images...), sounds, pictures, nil
}

// libraryVoice refuses a voice of a maker's library framy does not offer
// (jobs.LibraryVoices), as the queue did when it made the job: the voice
// may be a clone of someone's, made at Fish, which only goes cloned from a
// clip with the person's word.
func (p *Provider) libraryVoice(ctx context.Context, j jobs.Job) error {
	v, set := j.Settings["voice"]
	if !set || v == nil || !jobs.LibraryVoices(j.ModelID) {
		return nil
	}
	s, ok := v.(string)
	if !ok || p.cfg.LibraryVoice == nil {
		return &jobs.Error{Class: jobs.Invalid, Err: jobs.ErrNotLibraryVoice}
	}
	known, err := p.cfg.LibraryVoice(ctx, j.ModelID, s)
	switch {
	case err != nil:
		return &jobs.Error{Class: jobs.Internal, Err: err}
	case !known:
		return &jobs.Error{Class: jobs.Invalid, Err: jobs.ErrNotLibraryVoice}
	}
	return nil
}

// submitSpeech reads a voice. OpenRouter answers with the sound itself and
// its generation's id (X-Generation-Id), which the queue keeps as the job's
// provider id; the charge is read from GET /generation by that id.
//
// The request ends CostWait before the call's deadline, so the ask for the
// charge has time of its own: a voice cut short after its answer began is
// likely paid, and its cost is still read.
func (p *Provider) submitSpeech(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	call, err := speechRequest(j, time.Now())
	if err != nil {
		return jobs.Submission{}, err
	}
	if err := p.libraryVoice(ctx, j); err != nil {
		return jobs.Submission{}, err
	}
	if !call.free && freeGone(j) {
		return jobs.Submission{}, notFreeAnyMore(j)
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	raw, err := json.Marshal(call.body)
	if err != nil {
		return jobs.Submission{}, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	post, cancel := p.postContext(ctx)
	defer cancel()
	req, err := p.newRequest(post, key, http.MethodPost, p.cfg.Base+"/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return jobs.Submission{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/*, application/json;q=0.5")
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		if post.Err() != nil {
			return jobs.Submission{}, cutShort(post, fmt.Errorf("call openrouter: %w", err))
		}
		return jobs.Submission{}, transportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		pe := statusError(resp.StatusCode, resp.Header, data)
		if call.free {
			// The person's key has spent the day's free requests: the run
			// ends now, with the paid model to run instead.
			pe = freeDaily(pe, time.Now())
		}
		return jobs.Submission{}, pe
	}

	sub := jobs.Submission{}
	if id := strings.TrimSpace(resp.Header.Get("X-Generation-Id")); generationID.MatchString(id) {
		sub.ProviderJobID = id
	}
	res, err := p.readSpeech(post, resp, call)
	var pe *jobs.Error
	switch {
	case err == nil:
		sub.Outcome = &jobs.Outcome{Results: []jobs.Result{res}}
	case errors.As(err, &pe):
		// The provider took the request, and the voice is likely paid
		// whatever came of the answer: the run ends with the error and what
		// it cost.
		sub.Outcome = &jobs.Outcome{Err: pe}
	case sub.ProviderJobID == "":
		// The deadline or a stop, and no id to read a charge by.
		return jobs.Submission{}, cutShort(post, err)
	default:
		// The deadline or a stop after the answer began: the voice is
		// likely paid, so the run ends as cut short with its id, and what
		// it cost is still asked.
		sub.Outcome = &jobs.Outcome{Err: cutShort(post, err)}
	}
	if sub.ProviderJobID != "" {
		sub.Outcome.CostUSD = p.generationCost(ctx, j, key, sub.ProviderJobID)
	}
	return sub, nil
}

// postContext is the request's part of the call: it ends CostWait before
// ctx does, so the ask for the charge has its own time. A call too short to
// share is left whole.
func (p *Provider) postContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if d, ok := ctx.Deadline(); ok && time.Until(d) > 2*p.cfg.CostWait {
		return context.WithDeadline(ctx, d.Add(-p.cfg.CostWait))
	}
	return context.WithCancel(ctx)
}

// cutShort is a voice's request ended by its deadline, a timeout, or by a
// stop, interrupted, as the queue's classify reads them. Both say the run
// may have been paid.
func cutShort(ctx context.Context, err error) *jobs.Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &jobs.Error{Class: jobs.Timeout, Err: fmt.Errorf("the voice was not read within framy's limit, and the run may have been paid: %w", err)}
	}
	return &jobs.Error{Class: jobs.Interrupted, Err: fmt.Errorf("framy stopped while the voice was read, and the run may have been paid: %w", err)}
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
	if (call.format == "pcm" || (call.format == "wav" && rawTypes[contentType])) && !bytes.HasPrefix(data, []byte("RIFF")) {
		// Raw PCM, asked for as such or come without the header of the WAV
		// asked for: framy puts it in a WAV at its rate.
		rate := call.pcmRate
		if hz, err := strconv.Atoi(params["rate"]); err == nil && hz > 0 {
			rate = hz
		}
		if rate == 0 {
			return jobs.Result{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("openrouter answered the voice with raw PCM at a rate framy does not know; the run may have been paid")}
		}
		return jobs.Result{ContentType: "audio/wav", Data: wav(data, rate)}, nil
	}
	if contentType == "audio/pcm" || contentType == "" {
		// What was asked for, named by its format; storage reads the bytes.
		contentType = map[string]string{"mp3": "audio/mpeg", "wav": "audio/wav"}[call.format]
	}
	return jobs.Result{ContentType: contentType, Data: data}, nil
}

// PCMRate is the sample rate framy puts the raw PCM of an offer in when it
// asks for it as PCM, or 0 when the offer makes no PCM at a rate framy knows
// (the speech adapter would refuse it).
func PCMRate(of catalog.Offer) int {
	format, _, rate, err := speechFormat(of.ID, "pcm", of.Routes)
	if err != nil || format != "pcm" {
		return 0
	}
	return rate
}

// WAV puts raw PCM, mono and 16-bit little-endian, in a WAV of the given
// sample rate, as the adapter does with a voice that comes as PCM.
func WAV(pcm []byte, rate int) []byte { return wav(pcm, rate) }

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
// The record may come a moment after the sound, so a 404, a 429, a 5xx, a
// failed call or a record not written in full is asked again, within
// CostWait. Nothing it meets fails the run, which is made and paid: without
// an answer the cost is nil, the job keeps its estimate, labelled as one,
// and the log and framy_speech_cost_missing_total say so.
func (p *Provider) generationCost(ctx context.Context, j jobs.Job, key, id string) *float64 {
	ask, done := p.costContext(ctx)
	defer done()
	link := p.cfg.Base + "/generation?id=" + url.QueryEscape(id)
	status := 0
	for try := 0; ; try++ {
		cost, again, got := p.askCost(ask, key, link)
		if got != 0 {
			status = got
		}
		if cost != nil {
			return cost
		}
		if !again {
			break
		}
		pauses := p.cfg.costPauses
		pause := pauses[min(try, len(pauses)-1)]
		if !sleep(ask, pause) {
			break
		}
	}
	p.cfg.Log.Warn("voice cost not read; the run keeps its estimate", "job", j.ID, "generation", id, "status", status)
	metrics.SpeechCostMissing.Inc()
	return nil
}

// sleep waits d, and reports false when ctx ends first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// costContext bounds the ask for a voice's charge apart from its request:
// CostWait, on a context the end of ctx does not end, so a voice cut short
// is still priced. A stop leaves it stopCostWait from then.
func (p *Provider) costContext(ctx context.Context) (context.Context, func()) {
	wait := p.cfg.CostWait
	stopped := func() bool { return errors.Is(ctx.Err(), context.Canceled) }
	if stopped() {
		wait = min(wait, p.cfg.stopCostWait)
	}
	ask, cancel := context.WithTimeout(context.WithoutCancel(ctx), wait)
	var mu sync.Mutex
	var timer *time.Timer
	unhook := context.AfterFunc(ctx, func() {
		if !stopped() {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		timer = time.AfterFunc(p.cfg.stopCostWait, cancel)
	})
	return ask, func() {
		unhook()
		mu.Lock()
		if timer != nil {
			timer.Stop()
		}
		mu.Unlock()
		cancel()
	}
}

// askCost asks once. again says whether asking later may answer, and
// status is the HTTP status that came, 0 when none did.
func (p *Provider) askCost(ctx context.Context, key, link string) (cost *float64, again bool, status int) {
	ctx, cancel := context.WithTimeout(ctx, costTry)
	defer cancel()
	req, err := p.newRequest(ctx, key, http.MethodGet, link, nil)
	if err != nil {
		return nil, false, 0
	}
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		// A call that failed or took too long: the loop asks again while
		// CostWait lasts.
		return nil, true, 0
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return nil, true, status
	case status == http.StatusNotFound, status == http.StatusTooManyRequests, status >= 500:
		return nil, true, status
	case status != http.StatusOK:
		// The key may not read it (401, 403): asking again changes nothing.
		return nil, false, status
	}
	var g generation
	if json.Unmarshal(data, &g) != nil || g.Data == nil || g.Data.TotalCost == nil {
		// Not written in full yet.
		return nil, true, status
	}
	if g.Data.BYOK && g.Data.Upstream == nil {
		// A run on the account's own key of the upstream is billed twice,
		// and the upstream's half is not written yet: OpenRouter's fee
		// alone would be a cost too low.
		return nil, true, status
	}
	u := usage{Cost: g.Data.TotalCost, BYOK: g.Data.BYOK}
	if g.Data.Upstream != nil {
		u.CostDetails = &struct {
			Upstream *float64 `json:"upstream_inference_cost"`
		}{g.Data.Upstream}
	}
	return u.total(), false, status
}

// pollSpeech is asked only when the sound came and could not be kept: the
// queue asks the provider again for a run it holds. OpenRouter keeps no
// voice it streamed, so there is nothing to fetch, and the run ends as one
// made and not kept, with why the copy failed, as the queue wrote it on the
// job without its links. Its charge was written down before the copy.
func (p *Provider) pollSpeech(_ context.Context, j jobs.Job) (jobs.Outcome, error) {
	msg := "the voice could not be kept"
	if why := strings.TrimSpace(j.Error); why != "" {
		msg += " (" + why + ")"
	}
	return jobs.Outcome{}, &jobs.Error{Class: jobs.Storage, Err: errors.New(msg + ", and OpenRouter keeps no copy of it to fetch again")}
}

// The script of a dialogue is read as the Gemini and ElevenLabs adapters
// read one (gemini.Dialogue checks it before a price is given), so a text
// that is a dialogue on one offer is a dialogue on the others: each line
// that starts with "Name:" begins a turn, "Name (how to say it): words" or
// "Name [how]: words" gives the turn its own instructions, and a line
// without a name goes on with the turn before it. The name is a plain label
// of at most maxSpeakerWords words, and the colon after it is followed by a
// space or ends the line, so "We meet at 10:30 sharp." and "http://x.y: foo"
// are words and not a speaker.
var speakerLine = regexp.MustCompile(`^\s*([\p{L}\p{N}][\p{L}\p{N} _.'-]*?)\s*(?:[(\[]([^()\[\]]*)[)\]])?\s*:(?:\s+(.*)|$)`)

const (
	// maxSpeakerName bounds the name of a speaker in a script.
	maxSpeakerName = 32
	// maxSpeakerWords bounds it in words: a longer start of a line is a
	// sentence with a colon in it.
	maxSpeakerWords = 3
)

// speechTurn is one turn of a dialogue: 0 for the speaker who talks first,
// 1 for the other.
type speechTurn struct {
	speaker int
	text    string
	style   string
}

// dialogue is the input of a run of two speakers: the script's turns in
// order, the first speaker's in voice and the other's in second, each with
// its own instructions where the script gives some; a turn without them
// takes the request's (OpenRouter's text to speech guide, Multi-Speaker
// Input, 8 December 2026). OpenRouter gets the voices, never the names. A
// clip or a picture of a voice is not sent with it: Fish takes no reference
// with turns.
func dialogue(text, voice, second string, refs bool) ([]map[string]any, error) {
	switch {
	case refs:
		return nil, refused("a dialogue speaks with the model's voices, so it takes no clip or picture of a voice")
	case voice == "":
		return nil, refused("a dialogue names the voice of the first speaker as well as the second")
	}
	turns, err := speechScript(text)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, len(turns))
	for i, t := range turns {
		v := voice
		if t.speaker == 1 {
			v = second
		}
		out[i] = map[string]any{"text": t.text, "voice": v}
		if t.style != "" {
			out[i]["instructions"] = t.style
		}
	}
	return out, nil
}

// speechScript reads a two-speaker text into turns. The same name in
// another case is the same speaker.
func speechScript(text string) ([]speechTurn, error) {
	var turns []speechTurn
	var order []string
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := speakerLine.FindStringSubmatch(line); m != nil &&
			utf8.RuneCountInString(m[1]) <= maxSpeakerName && len(strings.Fields(m[1])) <= maxSpeakerWords {
			name := m[1]
			i := slices.IndexFunc(order, func(o string) bool { return strings.EqualFold(o, name) })
			if i < 0 {
				if len(order) == 2 {
					return nil, refused("a dialogue has two speakers, and line %d brings a third, %q; a line that starts with a word and a colon is read as a speaker, so a line that goes on with the turn before must not", n+1, name)
				}
				order = append(order, name)
				i = len(order) - 1
			}
			turns = append(turns, speechTurn{speaker: i, text: strings.TrimSpace(m[3]), style: strings.TrimSpace(m[2])})
			continue
		}
		if len(turns) == 0 {
			return nil, refused("a dialogue starts with a line of the form %q", "Name: words")
		}
		last := &turns[len(turns)-1]
		last.text += "\n" + line
	}
	if len(order) != 2 {
		return nil, refused("a dialogue needs lines of two speakers, and the text has %d", len(order))
	}
	for _, t := range turns {
		if strings.TrimSpace(t.text) == "" {
			return nil, refused("%s has a turn with no words", order[t.speaker])
		}
	}
	return turns, nil
}
