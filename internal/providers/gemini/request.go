// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// referencesParam is how the catalog says how many reference images a model
// takes. It is not a setting: the references are the job's inputs.
const referencesParam = "input_references"

// Settings of a video that are not catalog parameters, named as the
// OpenRouter adapter names them where they mean the same.
const (
	// framesSetting names which of the job's first inputs are frames: a list
	// of the model's frame types, such as ["first_frame", "last_frame"], one
	// per input in order. It is a catalog parameter too, whose values are the
	// types the model takes.
	framesSetting = "frame_images"
	// previousSetting continues or edits a video Omni made: the id of the
	// interaction that made it, on the same key.
	previousSetting = "previous_interaction_id"
)

// videoResolutions are the values of a video's resolution the API takes where
// the catalog's differ: the Interactions API writes 4K "4k".
var videoResolutions = map[string]string{"4K": "4k"}

// imageTypes are the formats of a reference image Gemini reads.
var imageTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/webp": true, "image/heic": true, "image/heif": true,
}

// videoTypes are the formats of a video framy keeps that Gemini reads, by the
// name Gemini knows them by: QuickTime is "video/mov" there.
var videoTypes = map[string]string{
	"video/mp4": "video/mp4", "video/quicktime": "video/mov", "video/webm": "video/webm", "video/mpeg": "video/mpeg",
}

// tasks are the offers that run one of a model's tasks rather than make a
// picture from words: the descriptor's id, which is the offer's model id, the
// model Google knows, and the task, generation_config.image_config.task
// (Gemini API's image generation page, 8 December 2026).
//
// An upscale takes pictures and no words: whatever words the run has are not
// sent, as with the upscalers on fal.ai, since Google refuses a prompt
// beside it, and so an aspect ratio, since the result keeps the shape of its
// input. Google makes one picture of each input.
//
// Layers (svg_layering) draw from words, as Google's every example does, a
// single turn with no tools. The answer holds one SVG, its layers <g>
// groups and its words live <text>, and a flattened preview of it, which
// framy does not keep: the SVG is the result.
var tasks = map[string]task{
	"gemini-nano-banana-3-upscale": {model: "gemini-nano-banana-3", name: taskUpscale},
	"gemini-nano-banana-3-svg":     {model: "gemini-nano-banana-3", name: taskSVG, words: true},
}

const (
	taskUpscale = "upscale"
	taskSVG     = "svg_layering"
)

type task struct {
	model, name string
	// words: the task takes a prompt, and needs one.
	words bool
}

// svgType is the format of a vector result.
const svgType = "image/svg+xml"

// interactionID is what an interaction's id looks like (v1_ and base64url),
// loosely: the id goes into a path, so only a plain run of characters is
// taken.
var interactionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,511}$`)

// request is the body of POST /interactions.
type request struct {
	Model            string            `json:"model"`
	Input            []inputBlock      `json:"input"`
	ResponseFormat   *responseFormat   `json:"response_format,omitempty"`
	GenerationConfig *generationConfig `json:"generation_config,omitempty"`
	Tools            []tool            `json:"tools,omitempty"`
	// ResponseModalities is sent for layers alone, as Google's example
	// sends it: words and pictures.
	ResponseModalities []string `json:"response_modalities,omitempty"`
	// PreviousInteractionID continues the conversation of an earlier run,
	// which Google must have stored.
	PreviousInteractionID string `json:"previous_interaction_id,omitempty"`
	// Background answers at once with the interaction's id; the run goes on
	// at Google and GET /interactions/{id} says where it is.
	Background bool `json:"background,omitempty"`
	// Store is always sent. An image sends false: framy keeps the results
	// itself, and Google then keeps neither the prompt nor the photos. A
	// video sends true, since Google refuses background without it and a
	// video is continued from the stored interaction.
	Store bool `json:"store"`
}

type inputBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Data     string `json:"data,omitempty"`
	// Resolution is how finely Gemini reads an image or a video:
	// media_resolution, set per part in the Interactions API.
	Resolution string `json:"resolution,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
	// MimeType is an image's format, PNG when absent.
	MimeType    string `json:"mime_type,omitempty"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	// ImageSize is an image's resolution, Resolution a video's.
	ImageSize  string `json:"image_size,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	// Duration is a video's length, such as "6s".
	Duration string `json:"duration,omitempty"`
	// Background is a picture's: auto, opaque or transparent (Nano Banana
	// 3). Not the request's Background, which runs it in the background.
	// Without MimeType an opaque picture comes as JPEG and a transparent one
	// as PNG; a transparent JPEG is refused.
	Background string `json:"background,omitempty"`
}

type generationConfig struct {
	ThinkingLevel string       `json:"thinking_level,omitempty"`
	ImageConfig   *imageConfig `json:"image_config,omitempty"`
	VideoConfig   *videoConfig `json:"video_config,omitempty"`
}

// videoConfig is Omni's. Task locks the mode a run is in, which Omni
// otherwise reads from the prompt and the files: Google asks for it only
// when the prompt alone does not pick the mode, since it limits the files a
// run takes (Gemini API's Omni page, 8 December 2026).
type videoConfig struct {
	Task string `json:"task,omitempty"`
}

// taskImageToVideo makes a video from its first frame.
const taskImageToVideo = "image_to_video"

type imageConfig struct {
	// Task is what the model does with the pictures: upscale.
	Task string `json:"task,omitempty"`
}

type tool struct {
	Type string `json:"type"`
	// SearchTypes of google_search: web_search, image_search or both. Web
	// search alone when absent.
	SearchTypes []string `json:"search_types,omitempty"`
}

// plan is a run that framy has checked, before anything is fetched or paid.
type plan struct {
	kind  catalog.Kind
	model string
	// prompt is empty for a task that takes no words.
	prompt string
	// task is the image task the run is, "" for none.
	task   string
	format *responseFormat
	config *generationConfig
	tools  []tool
	// detail is media_resolution, for every image and video sent.
	detail string
	// previous is the interaction a video continues.
	previous string
	// inputs are the files in the order they are sent: the first frame
	// before the last, then the rest as the job lists them.
	inputs []jobs.Input
}

// planFor checks the run against the offer's descriptor. What framy can tell
// is wrong comes back as refused, so nothing is paid for it:
//
//   - a setting the offer does not list, or a value it does not allow;
//   - a setting the catalog lists but this adapter does not know how to send,
//     which would otherwise be dropped without a word;
//   - more reference images than an image model takes, a file Gemini does
//     not read, or a video for a model that takes none.
//
// How many files of each kind a video takes is the catalog's to check
// (catalog.Inputs), before the job is made.
func planFor(j jobs.Job) (plan, error) {
	of := j.Offer
	video := j.Kind == catalog.Video
	if of.ProviderModelID == "" {
		return plan{}, refused("the offer %s has no model id", j.OfferID)
	}
	t, isTask := tasks[of.ProviderModelID]
	dish, isRecipe := recipes[of.ProviderModelID]
	switch {
	case (isTask || isRecipe) && video:
		return plan{}, refused("%s makes pictures, not videos", of.ID)
	case !isRecipe && (!isTask || t.words) && strings.TrimSpace(j.Prompt) == "":
		return plan{}, refused("the prompt is empty")
	}
	p := plan{kind: j.Kind, model: of.ProviderModelID, prompt: j.Prompt, inputs: j.Inputs, task: t.name}
	var config generationConfig
	if isTask {
		p.model = t.model
		if !t.words {
			p.prompt = ""
		}
		config.ImageConfig = &imageConfig{Task: t.name}
	}
	if isRecipe {
		p.model = "gemini-nano-banana-3"
	}
	takesVideo := slices.Contains(of.InputModalities, "video")
	images := 0
	for i, in := range j.Inputs {
		_, isVideo := videoTypes[in.ContentType]
		switch {
		case imageTypes[in.ContentType]:
			images++
		case isVideo && !takesVideo:
			return plan{}, refused("input %d is a video, and %s takes none", i+1, of.ID)
		case !isVideo && !takesVideo:
			return plan{}, refused("input %d is %q, and Gemini reads only PNG, JPEG, WebP, HEIC and HEIF images", i+1, in.ContentType)
		case !isVideo:
			return plan{}, refused("input %d is %q, and Gemini reads only images and MP4, QuickTime, WebM and MPEG videos", i+1, in.ContentType)
		}
		if in.URL == "" {
			return plan{}, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("input %d has no link", i+1)}
		}
	}
	if !video {
		if err := takesReferences(of, images); err != nil {
			return plan{}, err
		}
	}
	if t.name == taskUpscale && images == 0 {
		return plan{}, refused("%s upscales pictures, and the run has none", of.ID)
	}
	if isRecipe && images != 1 {
		return plan{}, refused("%s works on one picture, and the run has %d", of.ID, images)
	}

	var format responseFormat
	var frames []string
	web, imageSearch := false, false
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		switch {
		case video && name == framesSetting:
			list, err := frameTypes(of, v)
			if err != nil {
				return plan{}, err
			}
			frames = list
			continue
		case video && name == previousSetting:
			id, ok := v.(string)
			if !ok || !interactionID.MatchString(id) {
				return plan{}, refused("%s is not the id of an interaction", name)
			}
			p.previous = id
			continue
		}
		param, listed := of.Params[name]
		if !listed || name == referencesParam {
			return plan{}, refused("%s is not a setting of %s", name, of.ID)
		}
		if !accepts(param, v) {
			return plan{}, refused("%s=%v is not allowed for %s", name, v, of.ID)
		}
		s, _ := v.(string)
		switch name {
		case "resolution":
			if video {
				format.Resolution = cmp.Or(videoResolutions[s], s)
			} else {
				// The catalog writes image_size as the API reference
				// lists it: 512, 1K, 2K, 4K. The guide's "512px" is prose.
				format.ImageSize = s
			}
		case "aspect_ratio":
			if t.name == taskUpscale {
				return plan{}, refused("an upscale keeps the shape of its picture and takes no %s", name)
			}
			format.AspectRatio = s
		case "background":
			format.Background = s
		case "duration":
			// Google writes seconds as "6s"; the catalog may list either.
			if secs, isNumber := number(v); isNumber {
				s = fmt.Sprintf("%ds", int(secs))
			}
			format.Duration = s
		case "output_format":
			if t.name == taskSVG {
				return plan{}, refused("layers come as an SVG, and take no %s", name)
			}
			format.MimeType = "image/" + s
		case "thinking_level":
			config.ThinkingLevel = s
		case "google_search":
			web, _ = v.(bool)
		case "image_search":
			imageSearch, _ = v.(bool)
		case "media_resolution":
			p.detail = s
		case "n":
			// The catalog allows one; Gemini has no such field.
		case "max_layers", "map_kind":
			// A recipe says these in words (recipes.go).
			if !isRecipe {
				return plan{}, refused("framy does not send %s to Gemini yet", name)
			}
		default:
			return plan{}, refused("framy does not send %s to Gemini yet", name)
		}
	}
	if isRecipe {
		dish.cook(&p, j.Prompt, j.Settings, &format, &config)
	}
	if format.Background == "transparent" && format.MimeType == "image/jpeg" {
		return plan{}, refused("a transparent background needs output_format png, and a JPEG has none")
	}
	if len(frames) > 0 {
		var err error
		if p.inputs, err = framed(frames, j.Inputs); err != nil {
			return plan{}, err
		}
		if len(p.inputs) == 1 && p.previous == "" {
			// A first frame and nothing else: without the task Omni may
			// take the picture for a reference of what to show. Two frames
			// go without it, as Google's own example sends them.
			config.VideoConfig = &videoConfig{Task: taskImageToVideo}
		}
	}
	if config != (generationConfig{}) {
		p.config = &config
	}
	if t.name == taskSVG && (web || imageSearch) {
		return plan{}, refused("Google searches nothing while it draws layers")
	}
	switch {
	case web && imageSearch:
		p.tools = []tool{{Type: "google_search", SearchTypes: []string{"web_search", "image_search"}}}
	case imageSearch:
		p.tools = []tool{{Type: "google_search", SearchTypes: []string{"image_search"}}}
	case web:
		p.tools = []tool{{Type: "google_search"}}
	}
	if format != (responseFormat{}) {
		format.Type = "image"
		if video {
			format.Type = "video"
		}
		p.format = &format
	}
	return p, nil
}

// frameTypes reads the frame_images setting: types the offer takes, each
// once.
func frameTypes(of catalog.Offer, v any) ([]string, error) {
	var list []string
	switch l := v.(type) {
	case []string:
		list = l
	case []any:
		for _, e := range l {
			s, ok := e.(string)
			if !ok {
				return nil, refused("%s must list frame types such as first_frame", framesSetting)
			}
			list = append(list, s)
		}
	default:
		return nil, refused("%s must list frame types such as first_frame", framesSetting)
	}
	takes, listed := of.Params[framesSetting]
	seen := map[string]bool{}
	for _, f := range list {
		switch {
		case !listed:
			return nil, refused("%s takes no frame images", of.ID)
		case !accepts(takes, f):
			return nil, refused("%s does not take a frame of type %q", of.ID, f)
		case seen[f]:
			return nil, refused("two frames of type %q", f)
		}
		seen[f] = true
	}
	return list, nil
}

// framed puts the frames first, the first frame before the last, then the
// other files: Omni reads two pictures as a first and a last frame in the
// order they come, and takes a last frame only together with a first one.
// The prompt is sent as the person wrote it. The tags <FIRST_FRAME> and
// <LAST_FRAME> framy once put before it are deprecated, and Google asks for
// none in a prompt (Gemini API's Omni page, 8 December 2026).
func framed(frames []string, inputs []jobs.Input) ([]jobs.Input, error) {
	if len(frames) > len(inputs) {
		return nil, refused("%s names %d frames, and the run has %d files", framesSetting, len(frames), len(inputs))
	}
	at := map[string]int{}
	for i, f := range frames {
		if !imageTypes[inputs[i].ContentType] {
			return nil, refused("input %d is a frame, and a frame is an image", i+1)
		}
		at[f] = i
	}
	first, hasFirst := at["first_frame"]
	if !hasFirst {
		return nil, refused("Omni takes a last frame only together with a first one")
	}
	out := []jobs.Input{inputs[first]}
	if last, ok := at["last_frame"]; ok {
		out = append(out, inputs[last])
	}
	return append(out, inputs[len(frames):]...), nil
}

// takesReferences checks the number of reference images of an image model
// against the descriptor.
func takesReferences(of catalog.Offer, refs int) error {
	p, listed := of.Params[referencesParam]
	switch {
	case refs == 0 && listed && p.Min != nil && *p.Min > 0:
		return refused("%s needs a reference image", of.ID)
	case refs > 0 && !listed:
		return refused("%s takes no reference images", of.ID)
	case refs > 0 && p.Max != nil && float64(refs) > *p.Max:
		return refused("%s takes at most %v reference images, not %d", of.ID, *p.Max, refs)
	}
	return nil
}

// accepts says whether v is a value of p.
func accepts(p catalog.Param, v any) bool {
	switch p.Type {
	case catalog.Enum:
		return slices.ContainsFunc(p.Values, func(x any) bool { return same(x, v) })
	case catalog.Range:
		f, ok := number(v)
		return ok && f == math.Trunc(f) && (p.Min == nil || f >= *p.Min) && (p.Max == nil || f <= *p.Max)
	case catalog.Boolean:
		_, ok := v.(bool)
		return ok
	case catalog.Text:
		_, ok := v.(string)
		return ok
	}
	return false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// same compares a catalog value with a setting as JSON.
func same(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

// videoDetail is the media_resolution a video part goes with: ultra_high
// exists for pictures only (Google's media resolution page: 2,240 tokens for
// an image, none for a video frame), so a video takes high, its finest.
func videoDetail(level string) string {
	if level == "ultra_high" {
		return "high"
	}
	return level
}

// body builds the request once the files are fetched. An image's prompt goes
// first and the pictures after it, as Google's editing example does; a
// video's files go first and the words after them, as every Omni example
// does.
func (p plan) body(files []file) ([]byte, error) {
	media := make([]inputBlock, 0, len(files))
	for _, f := range files {
		b := inputBlock{Type: "image", MimeType: f.contentType, Data: base64.StdEncoding.EncodeToString(f.data), Resolution: p.detail}
		if name, isVideo := videoTypes[f.contentType]; isVideo {
			b.Type, b.MimeType = "video", name
			b.Resolution = videoDetail(p.detail)
		}
		media = append(media, b)
	}
	text := inputBlock{Type: "text", Text: p.prompt}
	r := request{
		Model: p.model, ResponseFormat: p.format, GenerationConfig: p.config, Tools: p.tools,
		PreviousInteractionID: p.previous,
	}
	switch {
	case p.kind == catalog.Video:
		r.Input = append(media, text)
		r.Background, r.Store = true, true
	case p.prompt == "":
		// A task that takes no words, such as an upscale.
		r.Input = media
	default:
		r.Input = append([]inputBlock{text}, media...)
	}
	if p.task == taskSVG {
		r.ResponseModalities = []string{"text", "image"}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	return raw, nil
}

// refused is a run the adapter does not send, since it would fail: framy's
// own words, before anything reaches the provider.
func refused(format string, args ...any) *jobs.Error {
	return &jobs.Error{Class: jobs.Invalid, Err: fmt.Errorf(format, args...)}
}
