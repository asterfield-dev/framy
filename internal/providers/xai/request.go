// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// referencesParam is how the catalog says how many pictures a model takes.
// It is not a setting: the pictures are the job's inputs.
const referencesParam = "input_references"

// Settings that are not catalog parameters.
const (
	// framesSetting names which of the job's first inputs are frames: a
	// list of the offer's frame types, first_frame and last_frame, one per
	// input in order. It is a catalog parameter too, whose values are the
	// types the model takes.
	framesSetting = "frame_images"
	// keyframesSetting places pictures inside a video 1.5 makes: a list of
	// times in seconds, one per input after the frames, each on a third of
	// a second and strictly inside the clip, four at most. The catalog has
	// no field for a keyframe's time yet, so only a job that names them
	// sends them.
	keyframesSetting = "keyframes"
)

// keyframeModels are the models that take keyframes: video 1.5 alone, not
// its Lite (SpaceXSI's video guide).
var keyframeModels = map[string]bool{"grok-imagine-video-1.5": true}

// maxKeyframes is the most keyframes a run takes.
const maxKeyframes = 4

// The endpoints of /v1/videos an offer's id may name after a slash.
const (
	videoGenerations = "generations"
	videoEdits       = "edits"
	videoExtensions  = "extensions"
)

// imageTypes are the pictures SpaceXSI takes: JPEG, PNG and WebP.
var imageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

// maxInlineBytes bounds a picture sent as a data URL. SpaceXSI publishes no
// limit for its image and video endpoints; 25 MiB is its limit for a
// picture in a chat.
const maxInlineBytes = 25 << 20

// call is a request framy has checked, before the key is asked for.
type call struct {
	kind catalog.Kind
	// path is under the API root, such as /images/edits.
	path string
	body map[string]any
}

// requestFor checks the run against the offer's descriptor and builds its
// request. What framy can tell is wrong comes back as refused, so nothing is
// paid for it:
//
//   - a setting the offer does not list, or a value it does not allow;
//   - a setting the catalog lists but this adapter does not know how to
//     send, which would otherwise be dropped without a word;
//   - a file SpaceXSI does not take, or more pictures than the model does;
//   - a video at 1080p with a last frame, keyframes or reference images,
//     which SpaceXSI makes at 720p at most.
//
// An offer's id is the model the API is called with, and after a slash the
// endpoint of /v1/videos it goes to (catalog/xai.yaml).
func requestFor(j jobs.Job) (call, error) {
	of := j.Offer
	model, endpoint, _ := strings.Cut(of.ProviderModelID, "/")
	if model == "" {
		return call{}, refused("the offer %s has no model id", j.OfferID)
	}
	for i, in := range j.Inputs {
		if err := checkLink(i, in); err != nil {
			return call{}, err
		}
	}
	switch {
	case j.Kind == catalog.Speech && endpoint == "":
		return speechRequest(j)
	case j.Kind == catalog.Image && endpoint == "":
		return imageRequest(j, model)
	case j.Kind == catalog.Video && (endpoint == "" || endpoint == videoGenerations):
		return videoRequest(j, model)
	case j.Kind == catalog.Video && (endpoint == videoEdits || endpoint == videoExtensions):
		return clipRequest(j, model, endpoint)
	}
	return call{}, refused("the offer %s names no endpoint framy knows", of.ID)
}

// checkLink holds an input to what SpaceXSI fetches: an https link or a
// base64 data URL.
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

// link is a file as SpaceXSI takes it.
func link(in jobs.Input) map[string]any { return map[string]any{"url": in.URL} }

// imageRequest builds POST /images/generations, or /images/edits when the
// run takes pictures: one goes as image, several as images, named <IMAGE_0>
// and on in the prompt.
func imageRequest(j jobs.Job, model string) (call, error) {
	of := j.Offer
	if strings.TrimSpace(j.Prompt) == "" {
		return call{}, refused("the prompt is empty")
	}
	for i, in := range j.Inputs {
		if !imageTypes[in.ContentType] {
			return call{}, refused("input %d is %q, and SpaceXSI takes only JPEG, PNG and WebP pictures", i+1, in.ContentType)
		}
	}
	if err := takesReferences(of, len(j.Inputs)); err != nil {
		return call{}, err
	}
	body := map[string]any{
		"model": model, "prompt": j.Prompt,
		// The pictures come in the answer, so framy keeps them before the
		// link on imgen.x.ai, of no stated lifetime, goes.
		"response_format": "b64_json",
		"user":            jobs.SafetyID(j.UserID),
	}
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
			// The API spells them 1k, 1.5k and 2k.
			s, _ := v.(string)
			body[name] = strings.ToLower(s)
		case "aspect_ratio", "quality":
			body[name] = v
		case "n":
			n, _ := number(v)
			body[name] = int(n)
		default:
			return call{}, refused("framy does not send %s to SpaceXSI yet", name)
		}
	}
	// Never auto: SpaceXSI bills the quality it served, so a price shown
	// before the run would not hold. A run with no choice goes at medium,
	// the default of the catalog, whoever built the job.
	if _, takes := of.Params["quality"]; takes && body["quality"] == nil {
		body["quality"] = "medium"
	}
	c := call{kind: catalog.Image, path: "/images/generations", body: body}
	switch len(j.Inputs) {
	case 0:
	case 1:
		c.path, body["image"] = "/images/edits", link(j.Inputs[0])
	default:
		images := make([]map[string]any, len(j.Inputs))
		for i, in := range j.Inputs {
			images[i] = link(in)
		}
		c.path, body["images"] = "/images/edits", images
	}
	return c, nil
}

// videoRequest builds POST /videos/generations: from words, from a first
// frame (image), a last frame, keyframes, or reference images (<IMAGE_0>
// and on, the first frame first when there is one).
func videoRequest(j jobs.Job, model string) (call, error) {
	of := j.Offer
	body := map[string]any{"model": model, "user": jobs.SafetyID(j.UserID)}
	if strings.TrimSpace(j.Prompt) != "" {
		body["prompt"] = j.Prompt
	}
	var frames []string
	var keyframes []float64
	duration := 8.0 // SpaceXSI's default
	resolution := ""
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		switch name {
		case framesSetting:
			list, err := frameTypes(of, v)
			if err != nil {
				return call{}, err
			}
			frames = list
			continue
		case keyframesSetting:
			if !keyframeModels[model] {
				return call{}, refused("%s takes no keyframes", of.ID)
			}
			list, err := times(v)
			if err != nil {
				return call{}, err
			}
			keyframes = list
			continue
		}
		if err := listed(of, name, v); err != nil {
			return call{}, err
		}
		switch name {
		case "duration":
			duration, _ = number(v)
			body[name] = int(duration)
		case "resolution":
			resolution, _ = v.(string)
			body[name] = resolution
		case "aspect_ratio", "generate_audio":
			body[name] = v
		default:
			return call{}, refused("framy does not send %s to SpaceXSI yet", name)
		}
	}

	if len(frames)+len(keyframes) > len(j.Inputs) {
		return call{}, refused("the run names %d frames and keyframes, and has %d files", len(frames)+len(keyframes), len(j.Inputs))
	}
	for i, in := range j.Inputs {
		if !imageTypes[in.ContentType] {
			return call{}, refused("input %d is %q, and SpaceXSI makes a video only from JPEG, PNG and WebP pictures", i+1, in.ContentType)
		}
	}
	for i, f := range frames {
		if f == "first_frame" {
			body["image"] = link(j.Inputs[i])
		} else {
			body["last_frame"] = link(j.Inputs[i])
		}
	}
	rest := j.Inputs[len(frames):]
	if len(keyframes) > 0 {
		if len(keyframes) > maxKeyframes {
			return call{}, refused("SpaceXSI takes at most %d keyframes, not %d", maxKeyframes, len(keyframes))
		}
		list := make([]map[string]any, len(keyframes))
		for i, t := range keyframes {
			// Strictly inside the clip, on the grid of a third of a second.
			if t <= 0 || t >= duration || math.Abs(t*3-math.Round(t*3)) > 1e-6 {
				return call{}, refused("a keyframe at %gs is not on a third of a second strictly inside a %gs video", t, duration)
			}
			list[i] = map[string]any{"image": link(rest[i]), "timestamp_s": t}
		}
		body["keyframes"] = list
		rest = rest[len(keyframes):]
	}
	if len(rest) > 0 {
		refs := make([]map[string]any, len(rest))
		for i, in := range rest {
			refs[i] = link(in)
		}
		body["reference_images"] = refs
	}
	if err := takesReferences(of, len(rest)); err != nil {
		return call{}, err
	}
	if len(frames) > 0 && len(rest) > 0 && !keyframeModels[model] {
		// Video 1.0 refuses a first frame beside reference images.
		return call{}, refused("%s takes a first frame or reference images, not both", of.ID)
	}
	_, last := body["last_frame"]
	if resolution == "1080p" && (last || len(keyframes) > 0 || len(rest) > 0) {
		return call{}, refused("SpaceXSI makes a video with a last frame, keyframes or reference images at 720p at most")
	}
	if _, first := body["image"]; !first && strings.TrimSpace(j.Prompt) == "" {
		return call{}, refused("the prompt is empty, and there is no first frame to start from")
	}
	return call{kind: catalog.Video, path: "/videos/" + videoGenerations, body: body}, nil
}

// clipRequest builds POST /videos/edits or /videos/extensions: one MP4 the
// prompt changes or carries on. An extension's duration is the part added.
func clipRequest(j jobs.Job, model, endpoint string) (call, error) {
	of := j.Offer
	if strings.TrimSpace(j.Prompt) == "" {
		return call{}, refused("the prompt is empty")
	}
	if len(j.Inputs) != 1 {
		return call{}, refused("%s takes one video, not %d files", of.ID, len(j.Inputs))
	}
	if in := j.Inputs[0]; in.ContentType != "video/mp4" {
		return call{}, refused("the source is %q, and SpaceXSI takes an MP4", in.ContentType)
	}
	body := map[string]any{"model": model, "prompt": j.Prompt, "video": link(j.Inputs[0])}
	if endpoint == videoEdits {
		// The reference lists user for an edit and not for an extension.
		body["user"] = jobs.SafetyID(j.UserID)
	}
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		if err := listed(of, name, v); err != nil {
			return call{}, err
		}
		switch {
		case name == "duration" && endpoint == videoExtensions:
			secs, _ := number(v)
			body[name] = int(secs)
		default:
			return call{}, refused("framy does not send %s to SpaceXSI's %s yet", name, endpoint)
		}
	}
	return call{kind: catalog.Video, path: "/videos/" + endpoint, body: body}, nil
}

// listed checks a setting against the offer: a parameter it lists, at a
// value it allows.
func listed(of catalog.Offer, name string, v any) error {
	p, ok := of.Params[name]
	switch {
	case !ok || name == referencesParam:
		return refused("%s is not a setting of %s", name, of.ID)
	case !accepts(p, v):
		return refused("%s=%v is not allowed for %s", name, v, of.ID)
	}
	return nil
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
	takes, ok := of.Params[framesSetting]
	seen := map[string]bool{}
	for _, f := range list {
		switch {
		case !ok:
			return nil, refused("%s takes no frame images", of.ID)
		case f != "first_frame" && f != "last_frame", !accepts(takes, f):
			return nil, refused("%s does not take a frame of type %q", of.ID, f)
		case seen[f]:
			return nil, refused("two frames of type %q", f)
		}
		seen[f] = true
	}
	return list, nil
}

// times reads the keyframes setting: a list of seconds.
func times(v any) ([]float64, error) {
	var raw []any
	switch l := v.(type) {
	case []float64:
		return l, nil
	case []any:
		raw = l
	default:
		return nil, refused("%s must list times in seconds", keyframesSetting)
	}
	out := make([]float64, len(raw))
	for i, e := range raw {
		t, ok := number(e)
		if !ok {
			return nil, refused("%s must list times in seconds", keyframesSetting)
		}
		out[i] = t
	}
	return out, nil
}

// takesReferences checks the number of pictures against the offer.
func takesReferences(of catalog.Offer, n int) error {
	p, ok := of.Params[referencesParam]
	switch {
	case n == 0 && ok && p.Min != nil && *p.Min > 0:
		return refused("%s needs a picture", of.ID)
	case n > 0 && !ok:
		return refused("%s takes no reference images", of.ID)
	case n > 0 && p.Max != nil && float64(n) > *p.Max:
		return refused("%s takes at most %v pictures, not %d", of.ID, *p.Max, n)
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
