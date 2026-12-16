// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// mode is which of a model's endpoints a run goes to, by what it is given.
type mode string

const (
	// T2I: words to a picture; I2I: pictures and words to a picture.
	// Vectorize: one picture and no words to a vector, where the model has
	// an endpoint for it apart from its text-to-vector one.
	T2I       mode = "t2i"
	I2I       mode = "i2i"
	Vectorize mode = "vectorize"
	// T2V: words to a video; I2V: from a start frame, and an end frame
	// where the model takes one; Ref2V: from reference pictures, clips and
	// sounds.
	T2V   mode = "t2v"
	I2V   mode = "i2v"
	Ref2V mode = "ref2v"
	// V2V: a clip changed (edited, upscaled, relit); Extend: a clip
	// carried on. A model that does both is two offers.
	V2V    mode = "v2v"
	Extend mode = "extend"
	// LipSync: a portrait made to speak a sound.
	LipSync mode = "lipsync"
	// TTS: words to speech.
	TTS mode = "tts"
)

// outputKind is what a run's result holds.
type outputKind string

const (
	outImage  outputKind = "image"
	outVideo  outputKind = "video"
	outSpeech outputKind = "speech"
)

// modeSpec is one endpoint of a model: its id, its price and how it differs
// from the model's other endpoints.
type modeSpec struct {
	// Endpoint is fal's endpoint id, such as "kling/v4/image-to-video".
	Endpoint string
	// UnitPrice is the USD of one billable unit of the endpoint, as fal's
	// pricing API gave it on 7 December 2026: what a run cost when the API
	// does not answer. The API's price wins.
	UnitPrice float64
	// Prompt and Image take the place of the model's PromptField and
	// ImageField on this endpoint.
	Prompt string
	Image  string
	// Omit are settings this endpoint has no field for: they are left out
	// of the body, as the run's other endpoints take them.
	Omit []string
	// AutoAspect is what an aspect ratio of "auto" becomes here: "16:9"
	// where the endpoint has no auto, "-" to leave the field out.
	AutoAspect string
	// Fixed are fields this endpoint always gets unless a setting gave one.
	Fixed map[string]any
}

// offerSpec is how one fal.ai model takes a run: the endpoint of each mode,
// where its files go, how framy's settings are named and written, and what
// its result holds. models.go keeps one for each offer of catalog/fal.yaml,
// under the offer's provider model id. Field names are fal's, from the
// endpoint's OpenAPI schema; a field whose name ends in "_urls" takes a
// list of links, any other one link.
type offerSpec struct {
	// Modes are the endpoints by mode. A run of a mode the model lacks is
	// refused before anything is sent.
	Modes map[mode]modeSpec

	// PromptField is where the words go, "prompt" when empty: "text" for
	// most voices. "-" sends none, for a model that takes only files.
	// PromptOptional lets a run with files go without words.
	PromptField    string
	PromptOptional bool

	// Where the files go. ImageField takes the pictures of a picture model;
	// a single-link field takes the first and MoreImagesField the rest.
	// StartFrameField and EndFrameField take the frames of an I2V run.
	// VideoField takes the clip of a V2V or Extend run, the clip a picture
	// model reads, or the clip a voice is performed to, which it then needs. AudioField takes the sound a video is made to
	// (LipSync). RefImageField, RefVideoField and RefAudioField take the
	// references: of a Ref2V run, beside the clip of a V2V or Extend run,
	// and the picture and sound a voice reads with. "-" keeps the pictures
	// for Adjust, which writes them as keyframes.
	ImageField      string
	MoreImagesField string
	StartFrameField string
	EndFrameField   string
	VideoField      string
	AudioField      string
	RefImageField   string
	RefVideoField   string
	RefAudioField   string

	// Rename renames a setting to the model's field: "n" to "num_images",
	// "generate_audio" to "audio". "-" sends the setting nowhere, for one
	// Adjust writes.
	Rename map[string]string
	// Values writes a setting's value as the model's, by framy's: quality
	// "minimal" as "very_low", aspect ratio "auto" as "adaptive", a codec
	// as a flag. A value not in the map goes as it is.
	Values map[string]map[string]any
	// ResLower and ResUpper write resolution in the model's case: 1K as
	// 1k, 480p as 480P.
	ResLower bool
	ResUpper bool
	// DurationUnit writes duration: a number when empty, "s" for "4s"
	// (Veo), "string" for "5" (Kling O3, Seedance).
	DurationUnit string
	// ImageSize writes aspect_ratio as the model's image_size preset:
	// "16:9" to "landscape_16_9". A value the map does not have is refused.
	ImageSize map[string]any
	// Fixed are fields every run gets unless a setting gave one.
	Fixed map[string]any
	// ExtraPrices holds fallback unit prices for alternate endpoints that
	// Adjust routes to (such as FLUX 3.1 quality=low -> flux-3.1/fast).
	ExtraPrices map[string]float64
	// Adjust writes what a table cannot: a size from two settings,
	// keyframes, a pair of settings the endpoint refuses.
	Adjust func(r *request) error

	// Output is what the result holds; the job's kind when empty.
	// IncludeLayers takes the layers of a picture split into layers
	// (layers[].url) beside it.
	Output        outputKind
	IncludeLayers bool
}

// unitPrice is the price of a unit of an endpoint the spec lists.
func (s offerSpec) unitPrice(endpoint string) (float64, bool) {
	for _, m := range s.Modes {
		if m.Endpoint == endpoint && m.UnitPrice > 0 {
			return m.UnitPrice, true
		}
	}
	if p := s.ExtraPrices[endpoint]; p > 0 {
		return p, true
	}
	return 0, false
}

// Settings and files framy reads before they become fields.
const (
	framesSetting     = "frame_images"
	referencesSetting = "input_references"
	firstFrame        = "first_frame"
	lastFrame         = "last_frame"
	// maxInlineBytes bounds a file sent as a data URL.
	maxInlineBytes = 25 << 20
)

// wholeSettings are settings fal reads as integers: a value with a
// fraction is refused rather than rounded.
var wholeSettings = map[string]bool{
	"n": true, "duration": true, "seed": true, "pitch": true, "fps": true, "max_layers": true, "image_creativity": true,
	"num_inference_steps": true, "frame_count": true, "frame_duration_ms": true, "output_compression": true,
}

// call is a request framy has checked before asking for the key.
type call struct {
	endpoint string
	body     map[string]any
}

// request is one run's request as it is written, for a spec's Adjust.
type request struct {
	of       catalog.Offer
	mode     mode
	endpoint string
	settings map[string]any
	body     map[string]any
	// refImages are the links of the reference pictures, in order, and
	// refVideos and refAudios those of the clips and sounds, for a field
	// of "-".
	refImages []string
	refVideos []string
	refAudios []string
}

// setting is a run's setting as text, "" when unset.
func (r *request) setting(name string) string {
	v := r.settings[name]
	if v == nil {
		return ""
	}
	if f, ok := floatNumber(v); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// requestFor checks the run against the offer and builds its request. What
// framy can tell is wrong comes back as refused, so nothing is sent for it.
func requestFor(j jobs.Job) (call, error) {
	of := j.Offer
	spec, ok := specs[of.ProviderModelID]
	if !ok {
		return call{}, refused("framy has no fal.ai request for %s", of.ProviderModelID)
	}
	if err := jobs.CheckVoice(j); err != nil {
		return call{}, err
	}
	if j.Kind == catalog.Speech {
		if limit := catalog.TextLimit(catalog.Model{Kind: catalog.Speech}, of); limit > 0 && utf8.RuneCountInString(j.Prompt) > limit {
			return call{}, refused("%s takes a text of up to %d characters", of.ID, limit)
		}
	}
	if j.Voice != nil {
		return call{}, refused("fal.ai keeps no voices; %s speaks with its own or with a sound attached", of.ID)
	}
	for i, in := range j.Inputs {
		if err := checkLink(i, in); err != nil {
			return call{}, err
		}
	}
	frames, err := readFrames(of, j.Settings[framesSetting])
	if err != nil {
		return call{}, err
	}
	if len(frames) > len(j.Inputs) {
		return call{}, refused("frame_images names %d frames, more than the %d files attached", len(frames), len(j.Inputs))
	}
	b := &builder{spec: spec, of: of, body: map[string]any{}}
	m, err := b.files(j.Kind, frames, j.Inputs, j.Prompt)
	if err != nil {
		return call{}, err
	}
	ms, ok := spec.Modes[m]
	if !ok || ms.Endpoint == "" {
		return call{}, refused("%s takes no %s run on fal.ai", of.ID, modeWords[m])
	}
	if !validEndpoint(ms.Endpoint) {
		return call{}, &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("the endpoint of %s is not a fal.ai endpoint id", of.ID)}
	}
	b.mode, b.ms = m, ms
	if err := b.prompt(j.Prompt, len(j.Inputs) > 0); err != nil {
		return call{}, err
	}
	if err := b.settings(j.Settings); err != nil {
		return call{}, err
	}
	for _, fixed := range []map[string]any{ms.Fixed, spec.Fixed} {
		for _, k := range slices.Sorted(maps.Keys(fixed)) {
			if _, set := b.body[k]; !set {
				b.body[k] = fixed[k]
			}
		}
	}
	endpoint := ms.Endpoint
	if spec.Adjust != nil {
		r := &request{of: of, mode: m, endpoint: endpoint, settings: j.Settings, body: b.body, refImages: b.refImages, refVideos: b.refVideos, refAudios: b.refAudios}
		if r.settings == nil {
			r.settings = map[string]any{}
		}
		if err := spec.Adjust(r); err != nil {
			return call{}, err
		}
		endpoint = r.endpoint
		if !validEndpoint(endpoint) {
			return call{}, &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("the endpoint of %s is not a fal.ai endpoint id", of.ID)}
		}
	}
	return call{endpoint: endpoint, body: b.body}, nil
}

var modeWords = map[mode]string{
	T2I: "text-to-image", I2I: "image edit", Vectorize: "image-to-vector", T2V: "text-to-video",
	I2V: "image-to-video", Ref2V: "reference-to-video", V2V: "video edit", Extend: "video extension",
	LipSync: "lip-sync", TTS: "text-to-speech",
}

// builder writes one request's body.
type builder struct {
	spec      offerSpec
	of        catalog.Offer
	mode      mode
	ms        modeSpec
	body      map[string]any
	refImages []string
	refVideos []string
	refAudios []string
}

// files puts the run's files in their fields and says which mode the run
// is. The first len(frames) files are the frames, in frame_images order.
func (b *builder) files(kind catalog.Kind, frames []string, inputs []jobs.Input, prompt string) (mode, error) {
	var images, videos, audios []jobs.Input
	for _, in := range inputs[len(frames):] {
		switch media(in.ContentType) {
		case "image":
			images = append(images, in)
		case "video":
			videos = append(videos, in)
		case "audio":
			audios = append(audios, in)
		default:
			return "", refused("a file is %q, which %s does not take", in.ContentType, b.of.ID)
		}
	}
	for i, in := range inputs[:len(frames)] {
		if media(in.ContentType) != "image" {
			return "", refused("frame %d is %q, not a picture", i+1, in.ContentType)
		}
	}
	s := b.spec
	switch kind {
	case catalog.Image:
		if len(frames)+len(audios) > 0 {
			return "", refused("%s takes only pictures", b.of.ID)
		}
		if err := b.put(s.VideoField, "clips", videos); err != nil {
			return "", err
		}
		if len(images)+len(videos) == 0 {
			return T2I, nil
		}
		m := I2I
		if _, ok := s.Modes[Vectorize]; ok && len(images) == 1 && len(videos) == 0 && strings.TrimSpace(prompt) == "" {
			m = Vectorize
		}
		field := s.ImageField
		if f := s.Modes[m].Image; f != "" {
			field = f
		}
		if s.MoreImagesField != "" && !strings.HasSuffix(field, "_urls") && len(images) > 1 {
			if err := b.put(field, "pictures", images[:1]); err != nil {
				return "", err
			}
			return m, b.put(s.MoreImagesField, "pictures", images[1:])
		}
		return m, b.put(field, "pictures", images)
	case catalog.Speech:
		if len(frames) > 0 || len(videos) > 0 && s.VideoField == "" {
			return "", refused("%s takes no pictures or clips as frames or videos", b.of.ID)
		}
		if s.VideoField != "" && len(videos) == 0 {
			return "", refused("%s needs a clip to work on", b.of.ID)
		}
		if err := b.put(s.VideoField, "a clip", videos); err != nil {
			return "", err
		}
		if err := b.put(s.RefAudioField, "a sound to read with", audios); err != nil {
			return "", err
		}
		return TTS, b.put(s.RefImageField, "pictures", images)
	case catalog.Video:
	default:
		return "", &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("framy cannot run a fal.ai %s", kind)}
	}
	if _, ok := s.Modes[LipSync]; ok {
		if len(frames)+len(videos) > 0 {
			return "", refused("%s takes a portrait and a sound, not frames or clips", b.of.ID)
		}
		if len(images) == 0 || len(audios) == 0 {
			return "", refused("%s needs a portrait and a sound to speak", b.of.ID)
		}
		if err := b.put(s.RefImageField, "a portrait", images); err != nil {
			return "", err
		}
		return LipSync, b.put(s.AudioField, "a sound", audios)
	}
	_, v2v := s.Modes[V2V]
	_, extend := s.Modes[Extend]
	if v2v || extend {
		// A model that works on a clip takes it first; what else it takes
		// is a reference beside it.
		m := V2V
		if !v2v {
			m = Extend
		}
		if len(frames) > 0 {
			return "", refused("%s takes a clip, not frames", b.of.ID)
		}
		if len(videos) == 0 {
			return "", refused("%s needs a clip to work on", b.of.ID)
		}
		if err := b.put(s.VideoField, "a clip", videos[:1]); err != nil {
			return "", err
		}
		if err := b.put(s.RefVideoField, "reference clips", videos[1:]); err != nil {
			return "", err
		}
		if err := b.put(s.RefAudioField, "reference sounds", audios); err != nil {
			return "", err
		}
		return m, b.put(s.RefImageField, "reference pictures", images)
	}
	if len(frames) > 0 {
		if len(images)+len(videos)+len(audios) > 0 {
			return "", refused("%s takes frames or references in one run, not both", b.of.ID)
		}
		for i, f := range frames {
			field, what := s.StartFrameField, "a start frame"
			if f == lastFrame {
				field, what = s.EndFrameField, "an end frame"
			}
			if err := b.put(field, what, inputs[i:i+1]); err != nil {
				return "", err
			}
		}
		return I2V, nil
	}
	if len(images)+len(videos)+len(audios) == 0 {
		return T2V, nil
	}
	if err := b.put(s.RefVideoField, "reference clips", videos); err != nil {
		return "", err
	}
	if err := b.put(s.RefAudioField, "reference sounds", audios); err != nil {
		return "", err
	}
	return Ref2V, b.put(s.RefImageField, "reference pictures", images)
}

// put sends files in a field: one link, or a list where the field takes
// one. Files the model has no field for are refused. Files for a field of
// "-" are kept for Adjust, by what they are.
func (b *builder) put(field, what string, files []jobs.Input) error {
	if len(files) == 0 {
		return nil
	}
	switch {
	case field == "":
		return refused("%s takes no %s", b.of.ID, what)
	case field == "-":
		for _, f := range files {
			switch media(f.ContentType) {
			case "video":
				b.refVideos = append(b.refVideos, f.URL)
			case "audio":
				b.refAudios = append(b.refAudios, f.URL)
			default:
				b.refImages = append(b.refImages, f.URL)
			}
		}
		return nil
	case !strings.HasSuffix(field, "_urls"):
		if len(files) > 1 || b.body[field] != nil {
			return refused("%s takes one file as %s, not %d", b.of.ID, what, len(files))
		}
		b.body[field] = files[0].URL
		return nil
	}
	list, _ := b.body[field].([]string)
	for _, f := range files {
		list = append(list, f.URL)
	}
	b.body[field] = list
	return nil
}

// prompt puts the words in their field.
func (b *builder) prompt(text string, files bool) error {
	field := b.spec.PromptField
	if b.ms.Prompt != "" {
		field = b.ms.Prompt
	}
	if field == "" {
		field = "prompt"
	}
	switch {
	case field == "-":
		return nil
	case strings.TrimSpace(text) != "":
		b.body[field] = text
	case !b.spec.PromptOptional || !files:
		return refused("the prompt is empty")
	}
	return nil
}

// settings writes the run's settings as the model's fields.
func (b *builder) settings(settings map[string]any) error {
	s := b.spec
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		v := settings[name]
		if v == nil || name == framesSetting || name == referencesSetting {
			continue
		}
		if err := listed(b.of, name, v, settings); err != nil {
			// Accept legacy Title Case voice names (e.g. HeyGen alpha.24 jobs)
			// beside the lowercase catalog values.
			if name == "voice" && s.Values["voice"] != nil {
				if raw, ok := v.(string); ok {
					if low := strings.ToLower(raw); low != raw {
						if _, mapped := s.Values["voice"][low]; mapped && listed(b.of, name, low, settings) == nil {
							v = low
							err = nil
						}
					}
				}
			}
			if err != nil {
				return err
			}
		}
		if text, ok := v.(string); ok && strings.TrimSpace(text) == "" {
			// A blank text, as a system prompt left empty, is no setting.
			continue
		}
		if slices.Contains(b.ms.Omit, name) {
			continue
		}
		field := name
		if to, ok := s.Rename[name]; ok {
			field = to
		}
		if field == "-" {
			continue
		}
		word := fmt.Sprint(v)
		if f, ok := floatNumber(v); ok {
			word = strconv.FormatFloat(f, 'f', -1, 64)
		}
		if name == "aspect_ratio" {
			if s.ImageSize != nil {
				field = "image_size"
			}
			if word == "auto" && b.ms.AutoAspect != "" {
				if b.ms.AutoAspect != "-" {
					b.body[field] = b.ms.AutoAspect
				}
				continue
			}
		}
		if x, ok := s.Values[name][word]; ok {
			b.body[field] = x
			continue
		}
		switch name {
		case "aspect_ratio":
			if s.ImageSize != nil {
				size, ok := s.ImageSize[word]
				if !ok {
					return refused("%s has no image size for aspect ratio %v", b.of.ID, v)
				}
				b.body[field] = size
				continue
			}
		case "resolution":
			switch {
			case s.ResLower:
				word = strings.ToLower(word)
			case s.ResUpper:
				word = strings.ToUpper(word)
			}
			b.body[field] = word
			continue
		case "duration":
			secs, ok := floatNumber(v)
			if !ok {
				return refused("duration must be a number")
			}
			switch s.DurationUnit {
			case "s":
				b.body[field] = word + "s"
			case "string":
				b.body[field] = word
			default:
				b.body[field] = number(secs)
			}
			continue
		}
		if f, ok := floatNumber(v); ok {
			b.body[field] = number(f)
		} else {
			b.body[field] = v
		}
	}
	return nil
}

// number writes a whole number as an integer, so 4 does not go as 4.0 to
// a field fal reads as an int.
func number(f float64) any {
	if math.Trunc(f) == f && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

// media is the kind of a file by its content type.
func media(contentType string) string {
	kind, _, _ := strings.Cut(strings.ToLower(contentType), "/")
	switch kind {
	case "image", "video", "audio":
		return kind
	}
	return ""
}

// checkLink holds an input to what fal fetches: an https link or a base64
// data URL.
func checkLink(i int, in jobs.Input) error {
	switch {
	case in.URL == "":
		return &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("input %d has no link", i+1)}
	case strings.HasPrefix(in.URL, "https://"):
	case strings.HasPrefix(in.URL, "data:"):
		meta, data, found := strings.Cut(in.URL, ",")
		if !found || !strings.HasSuffix(meta, ";base64") {
			return refused("input %d is a data URL that is not base64", i+1)
		}
		if n := base64.StdEncoding.DecodedLen(len(data)); n > maxInlineBytes {
			return refused("input %d is %d MiB, more than framy sends inline", i+1, n>>20)
		}
	default:
		return refused("input %d is neither an https link nor a data URL", i+1)
	}
	return nil
}

// readFrames reads frame_images: the roles of the first files, a first
// frame and, after it, a last one.
func readFrames(of catalog.Offer, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var list []string
	switch v := raw.(type) {
	case []string:
		list = v
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, refused("frame_images must be a list of frame roles")
			}
			list = append(list, s)
		}
	default:
		return nil, refused("frame_images must be a list of frame roles")
	}
	if len(list) == 0 {
		return nil, nil
	}
	p, ok := of.Params[framesSetting]
	if !ok {
		return nil, refused("%s takes no frame images", of.ID)
	}
	seen := map[string]bool{}
	for _, f := range list {
		if seen[f] {
			return nil, refused("frame_images lists %q twice", f)
		}
		if f != firstFrame && f != lastFrame || !slices.ContainsFunc(p.Values, func(v any) bool { return fmt.Sprint(v) == f }) {
			return nil, refused("%s does not take %q in frame_images", of.ID, f)
		}
		seen[f] = true
	}
	if seen[lastFrame] && !seen[firstFrame] {
		return nil, refused("%s needs a first frame beside a last frame", of.ID)
	}
	return list, nil
}

// listed checks a setting against the offer: a parameter it lists, at a
// value it allows. While output_format is gif an enum also takes its
// GIFValues, a GIF's frame sizes.
func listed(of catalog.Offer, name string, v any, settings map[string]any) error {
	p, ok := of.Params[name]
	if !ok {
		return refused("%s is not a setting of %s", name, of.ID)
	}
	switch p.Type {
	case catalog.Enum:
		values := p.Values
		if fmt.Sprint(settings["output_format"]) == "gif" {
			values = append(slices.Clone(values), p.GIFValues...)
		}
		for _, allowed := range values {
			if sameValue(allowed, v) {
				if !catalog.Allows(of, name, v, settings) {
					return refused("%s does not allow %s = %v with the other settings", of.ID, name, v)
				}
				return nil
			}
		}
		return refused("%s does not take %v for %s", of.ID, v, name)
	case catalog.Range, catalog.Integer:
		n, ok := floatNumber(v)
		if !ok {
			return refused("%s must be a number", name)
		}
		if p.Min != nil && n < *p.Min || p.Max != nil && n > *p.Max {
			return refused("%s = %v is outside what %s takes", name, v, of.ID)
		}
		if (wholeSettings[name] || p.Type == catalog.Integer) && math.Trunc(n) != n {
			return refused("%s must be a whole number", name)
		}
		return nil
	case catalog.Boolean:
		if _, ok := v.(bool); !ok {
			return refused("%s must be true or false", name)
		}
		return nil
	case catalog.Text:
		if _, ok := v.(string); !ok {
			return refused("%s must be text", name)
		}
		return nil
	}
	return refused("%s has a type framy does not send, %q", name, p.Type)
}

func sameValue(a, b any) bool {
	if an, aok := floatNumber(a); aok {
		if bn, bok := floatNumber(b); bok {
			return an == bn
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func floatNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return float64(x), !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// refused is a run the adapter does not send, since it would fail: framy's
// own words, before anything reaches the provider.
func refused(format string, args ...any) *jobs.Error {
	return &jobs.Error{Class: jobs.Invalid, Err: fmt.Errorf(format, args...)}
}
