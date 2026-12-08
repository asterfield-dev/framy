// SPDX-License-Identifier: Apache-2.0
package alibaba

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// Model IDs served by Alibaba Cloud Model Studio Token Plan.
const (
	modelQwenImage3Pro = "qwen-image-3.0-pro"
	modelWan27Image    = "wan2.7-image"
	modelWan27ImagePro = "wan2.7-image-pro"
	modelWan30Video    = "wan3.0-video"
	modelWan30Prime    = "wan3.0-video-prime"
	modelHappyWan      = "happywan"
	modelHappyHorse11  = "happyhorse-1.1"
	modelQwenAudioTTS  = "qwen-audio-3.0-tts-plus"
)

// DashScope API paths under the Token Plan regional root.
const (
	imagePath  = "/api/v1/services/aigc/multimodal-generation/generation"
	videoPath  = "/api/v1/services/aigc/video-generation/video-synthesis"
	speechPath = "/api/v1/services/audio/tts/SpeechSynthesizer"
	taskPath   = "/api/v1/tasks/"
)

const (
	referencesParam = "input_references"
	framesSetting   = "frame_images"
	maxInlineBytes  = 25 << 20
)

var (
	imageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/bmp": true}
	videoTypes = map[string]bool{"video/mp4": true, "video/quicktime": true, "video/webm": true}
	audioTypes = map[string]bool{"audio/mpeg": true, "audio/wav": true, "audio/x-wav": true, "audio/ogg": true, "audio/mp4": true, "audio/aac": true}
)

// call is a request framy has checked before asking for the key.
type call struct {
	kind        catalog.Kind
	model       string
	path        string
	body        map[string]any
	inputImages int
	resolution  string
	format      string
}

// requestFor checks the run against the offer's descriptor and builds its
// DashScope request. What framy can tell is wrong comes back as refused, so
// nothing is sent for it.
func requestFor(j jobs.Job) (call, error) {
	of := j.Offer
	model := of.ProviderModelID
	if model == "" {
		return call{}, refused("the offer %s has no model id", j.OfferID)
	}
	for i, in := range j.Inputs {
		if err := checkLink(i, in); err != nil {
			return call{}, err
		}
	}
	switch j.Kind {
	case catalog.Image:
		return imageRequest(j, model)
	case catalog.Video:
		return videoRequest(j, model)
	case catalog.Speech:
		return speechRequest(j, model)
	}
	return call{}, refused("the offer %s names no endpoint framy knows", of.ID)
}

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

// imageRequest builds POST /api/v1/services/aigc/multimodal-generation/generation
// for qwen-image-3.0-pro, wan2.7-image and wan2.7-image-pro.
func imageRequest(j jobs.Job, model string) (call, error) {
	of := j.Offer
	if strings.TrimSpace(j.Prompt) == "" {
		return call{}, refused("the prompt is empty")
	}
	for i, in := range j.Inputs {
		if !imageTypes[in.ContentType] {
			return call{}, refused("input %d is %q, and Alibaba takes only JPEG, PNG, WebP or BMP pictures", i+1, in.ContentType)
		}
	}
	if err := takesReferences(of, len(j.Inputs)); err != nil {
		return call{}, err
	}
	content := make([]map[string]any, 0, len(j.Inputs)+1)
	for _, in := range j.Inputs {
		content = append(content, map[string]any{"image": in.URL})
	}
	content = append(content, map[string]any{"text": j.Prompt})

	params := map[string]any{"watermark": false}
	var res, aspect string
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		if err := listed(of, name, v); err != nil {
			return call{}, err
		}
		switch name {
		case "resolution":
			res = fmt.Sprint(v)
		case "aspect_ratio":
			aspect = fmt.Sprint(v)
		case "n":
			n, _ := wholeNumber(v)
			params["n"] = n
		case "seed":
			seed, _ := wholeNumber(v)
			params["seed"] = seed
		default:
			return call{}, refused("framy cannot send %s to Alibaba yet", name)
		}
	}
	if sz := imageSize(model, res, aspect); sz != "" {
		params["size"] = sz
	}
	body := map[string]any{
		"model": model,
		"input": map[string]any{
			"messages": []map[string]any{
				{"role": "user", "content": content},
			},
		},
		"parameters": params,
	}
	return call{
		kind:        catalog.Image,
		model:       model,
		path:        imagePath,
		body:        body,
		inputImages: len(j.Inputs),
		resolution:  res,
	}, nil
}

// imageSize turns resolution (1K/2K/4K) and aspect_ratio into DashScope's
// size parameter. Wan 2.7 accepts tier keywords ("1K"/"2K"/"4K") when no
// fixed aspect ratio is requested, and W*H multiples of 32 otherwise; Qwen
// Image 3 Pro takes W*H multiples of 16 within 512..2048.
func imageSize(model, res, aspect string) string {
	if res == "" && (aspect == "" || aspect == "auto") {
		return ""
	}
	if res == "" {
		res = "1K"
	}
	if model == modelWan27Image || model == modelWan27ImagePro {
		if aspect == "" || aspect == "auto" {
			return strings.ToUpper(res)
		}
		maxSide := 2048
		if model == modelWan27ImagePro {
			maxSide = 4096
		}
		return scaledSize(res, aspect, 32, maxSide)
	}
	if aspect == "" || aspect == "auto" {
		aspect = "1:1"
	}
	return scaledSize(res, aspect, 16, 2048)
}

func scaledSize(res, aspect string, step, maxSide int) string {
	rw, rh, ok := parseRatio(aspect)
	if !ok {
		rw, rh = 1, 1
	}
	var base float64
	switch strings.ToUpper(res) {
	case "4K":
		base = 4096
	case "2K":
		base = 2048
	default:
		base = 1024
	}
	// Preserve target area base*base while respecting aspect ratio and maxSide.
	area := base * base
	w := math.Sqrt(area * rw / rh)
	h := w * rh / rw
	if hi := math.Max(w, h); hi > float64(maxSide) {
		scale := float64(maxSide) / hi
		w *= scale
		h *= scale
	}
	wi := roundStep(w, step, 512, maxSide)
	hi := roundStep(h, step, 512, maxSide)
	return fmt.Sprintf("%d*%d", wi, hi)
}

func parseRatio(s string) (float64, float64, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	w, err1 := strconv.ParseFloat(a, 64)
	h, err2 := strconv.ParseFloat(b, 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func roundStep(v float64, step, minV, maxV int) int {
	n := int(math.Floor(v/float64(step))) * step
	if n < minV {
		n = minV
	}
	if n > maxV {
		n = maxV
	}
	return n
}

// videoRequest builds POST /api/v1/services/aigc/video-generation/video-synthesis
// for wan3.0-video, wan3.0-video-prime, happywan and happyhorse-1.1. The first
// three take every kind of input under one model id; HappyHorse 1.1 is one
// offer in the catalog and three model ids on DashScope, chosen by what the
// run brings (happyModel).
func videoRequest(j jobs.Job, model string) (call, error) {
	of := j.Offer
	frames, err := readFrames(of, j.Settings[framesSetting])
	if err != nil {
		return call{}, err
	}
	if len(frames) > len(j.Inputs) {
		return call{}, refused("frame_images names %d frames, more than the %d attached files", len(frames), len(j.Inputs))
	}
	var media []map[string]any
	var refImages, refVideos, refAudios int
	for i, in := range j.Inputs {
		if i < len(frames) {
			if !imageTypes[in.ContentType] {
				return call{}, refused("frame %d is %q, not a picture", i+1, in.ContentType)
			}
			media = append(media, map[string]any{"type": frames[i], "url": in.URL})
			continue
		}
		switch {
		case imageTypes[in.ContentType]:
			if len(frames) > 0 {
				return call{}, refused("%s does not mix frame images and reference images in one run", of.ID)
			}
			refImages++
			media = append(media, map[string]any{"type": "reference_image", "url": in.URL})
		case videoTypes[in.ContentType]:
			if !slices.Contains(of.InputModalities, "video") {
				return call{}, refused("%s takes no reference videos", of.ID)
			}
			refVideos++
			media = append(media, map[string]any{"type": "reference_video", "url": in.URL})
		case audioTypes[in.ContentType]:
			if !slices.Contains(of.InputModalities, "audio") {
				return call{}, refused("%s takes no reference audio", of.ID)
			}
			refAudios++
			media = append(media, map[string]any{"type": "reference_audio", "url": in.URL})
		default:
			return call{}, refused("input %d is %q, which %s does not accept", i+1, in.ContentType, of.ID)
		}
	}
	if refImages > 0 {
		if err := takesReferences(of, refImages); err != nil {
			return call{}, err
		}
	}
	maxClips := 5
	if model == modelHappyWan {
		// HappyWan takes more references than Wan 3.0; 10 is what the
		// overlay offers for the model (alibaba/happy-wan).
		maxClips = 10
	}
	if refVideos > maxClips {
		return call{}, refused("%s takes at most %d reference videos, not %d", of.ID, maxClips, refVideos)
	}
	if refAudios > maxClips {
		return call{}, refused("%s takes at most %d reference audio clips, not %d", of.ID, maxClips, refAudios)
	}
	if strings.TrimSpace(j.Prompt) == "" && len(media) == 0 {
		return call{}, refused("the prompt and attached media cannot both be empty")
	}

	input := map[string]any{}
	if strings.TrimSpace(j.Prompt) != "" {
		input["prompt"] = j.Prompt
	}
	if len(media) > 0 {
		input["media"] = media
	}
	params := map[string]any{"watermark": false}
	var res string
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil || name == framesSetting {
			continue
		}
		if err := listed(of, name, v); err != nil {
			return call{}, err
		}
		switch name {
		case "resolution":
			res = fmt.Sprint(v)
			params["resolution"] = strings.ToUpper(res)
		case "duration":
			d, _ := wholeNumber(v)
			params["duration"] = d
		case "aspect_ratio":
			a := fmt.Sprint(v)
			if a == "auto" {
				params["ratio"] = "adaptive"
			} else {
				params["ratio"] = a
			}
		case "generate_audio":
			params["audio"] = v.(bool)
		case "seed":
			seed, _ := wholeNumber(v)
			params["seed"] = seed
		case "negative_prompt":
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				params["negative_prompt"] = s
			}
		default:
			return call{}, refused("framy cannot send %s to Alibaba yet", name)
		}
	}
	if model == modelHappyHorse11 {
		model = happyModel(len(frames), len(media)-len(frames))
		if len(frames) > 0 {
			// happyhorse-1.1-i2v takes its aspect ratio from the start frame.
			delete(params, "ratio")
		}
	}
	body := map[string]any{
		"model":      model,
		"input":      input,
		"parameters": params,
	}
	return call{
		kind:       catalog.Video,
		model:      model,
		path:       videoPath,
		body:       body,
		resolution: res,
	}, nil
}

// happyModel is the DashScope model id of a HappyHorse 1.1 run: frames go to
// image-to-video, references to reference-to-video, a prompt alone to
// text-to-video. videoRequest has already refused frames mixed with
// reference images.
func happyModel(frames, refs int) string {
	switch {
	case frames > 0:
		return modelHappyHorse11 + "-i2v"
	case refs > 0:
		return modelHappyHorse11 + "-r2v"
	}
	return modelHappyHorse11 + "-t2v"
}

func takesReferences(of catalog.Offer, n int) error {
	if n == 0 {
		return nil
	}
	p, ok := of.Params[referencesParam]
	if !ok || p.Max == nil || int(*p.Max) == 0 {
		return refused("%s takes no reference images", of.ID)
	}
	if n > int(*p.Max) {
		return refused("%s takes at most %d reference images, not %d", of.ID, int(*p.Max), n)
	}
	return nil
}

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
		if !slices.ContainsFunc(p.Values, func(v any) bool { return fmt.Sprint(v) == f }) {
			return nil, refused("%s does not accept %q in frame_images", of.ID, f)
		}
		seen[f] = true
	}
	if seen["last_frame"] && !seen["first_frame"] {
		return nil, refused("%s needs a first frame beside a last frame", of.ID)
	}
	return list, nil
}

func listed(of catalog.Offer, name string, v any) error {
	p, ok := of.Params[name]
	if !ok {
		return refused("%s is not a setting of %s", name, of.ID)
	}
	switch p.Type {
	case catalog.Enum:
		for _, allowed := range p.Values {
			if sameValue(allowed, v) {
				return nil
			}
		}
		return refused("%s does not accept %v for %s", of.ID, v, name)
	case catalog.Range:
		n, ok := floatNumber(v)
		if !ok {
			return refused("%s must be a number", name)
		}
		if (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
			return refused("%s = %v is outside %v..%v", name, v, *p.Min, *p.Max)
		}
		if (name == "n" || name == "seed" || name == "duration") && math.Trunc(n) != n {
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
	return refused("%s has unsupported type %q", name, p.Type)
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

func wholeNumber(v any) (int, bool) {
	f, ok := floatNumber(v)
	if !ok || math.Trunc(f) != f {
		return 0, false
	}
	return int(f), true
}
