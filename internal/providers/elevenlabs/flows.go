// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Flows Image and Video (a Pro plan or above, and a key allowed Image & Video).
// A picture is POST /v1/flows/image and a video POST /v1/flows/video; each
// answers with a generation id, and GET /v1/flows/{image,video}/{id} says where
// it is, then holds a signed link of the result for about an hour.
//
// Every request is a body of one model's own: ElevenLabs rejects a field the
// model does not have (additionalProperties is false), so each model below
// lists the fields it takes, and a setting outside them is refused before
// anything is sent. The OpenAPI specification it is written from was read on
// 6 December 2026 (https://api.elevenlabs.io/openapi.json).

const (
	// inlineMax is the largest file sent inside the body, as base64; a larger
	// one is uploaded as an asset (POST /v1/assets) and named by its id.
	inlineMax = 18 << 20
	// inlineBudget is the most bytes of files one body carries inline, so a
	// run with thirty references does not make a body of hundreds of MiB.
	inlineBudget = 36 << 20
)

// inlineTypes are the media types a body takes as base64, by kind.
var inlineTypes = map[string][]string{
	"image": {"image/jpeg", "image/png", "image/webp", "image/heic", "image/heif"},
	"video": {"video/mp4", "video/quicktime", "video/webm"},
	"audio": {"audio/mpeg", "audio/wav"},
}

type imageSpec struct {
	// fields are the settings the model's request has.
	fields []string
	// images is how many pictures it takes in all.
	images int
}

var gptFields = []string{"quality", "aspect_ratio", "resolution", "background"}

var imageModels = map[string]imageSpec{
	"gpt-image-2.6-sunburst":      {fields: gptFields, images: 10},
	"gpt-image-2.6-flare":         {fields: gptFields, images: 10},
	"gpt-image-2.5-sunburst":      {fields: gptFields, images: 10},
	"gpt-image-2.5-flare":         {fields: gptFields, images: 10},
	"gpt-image-2":                 {fields: []string{"quality", "aspect_ratio", "resolution"}, images: 10},
	"gemini-3-pro-image":          {fields: []string{"aspect_ratio", "resolution"}, images: 10},
	"gemini-3.1-flash-image":      {fields: []string{"aspect_ratio", "resolution"}, images: 14},
	"gemini-3.1-flash-lite-image": {fields: []string{"aspect_ratio", "resolution"}, images: 14},
	"bytedance-seedream-5-pro":    {fields: []string{"aspect_ratio", "resolution", "seed"}, images: 10},
	"bytedance-seedream-5-lite":   {fields: []string{"aspect_ratio", "resolution", "seed"}, images: 10},
}

type family int

const (
	veo family = iota
	seedance
	aurora
)

type videoSpec struct {
	family family
	fields []string
	// images, videos and audios are how many references of each kind it takes.
	images, videos, audios int
	// lowerResolution: the model names 4K as "4k".
	lowerResolution bool
}

var (
	veoFields      = []string{"negative_prompt", "seed", "enhance_prompt", "duration", "aspect_ratio", "resolution", "generate_audio"}
	seedanceFields = []string{"aspect_ratio", "resolution", "duration", "generate_audio", "seed"}
)

var videoModels = map[string]videoSpec{
	"veo-3.1-generate-001":       {family: veo, fields: veoFields, images: 3},
	"veo-3.1-fast-generate-001":  {family: veo, fields: veoFields, images: 3},
	"bytedance-seedance-v2":      {family: seedance, fields: seedanceFields, images: 9, videos: 3, audios: 3, lowerResolution: true},
	"bytedance-seedance-v2-fast": {family: seedance, fields: seedanceFields, images: 9, videos: 3, audios: 3, lowerResolution: true},
	"bytedance-seedance-v2-mini": {family: seedance, fields: seedanceFields, images: 9, videos: 3, audios: 3, lowerResolution: true},
	// Seedance 2.5 has no seed.
	"bytedance-seedance-v2.5": {family: seedance, fields: []string{"aspect_ratio", "resolution", "duration", "generate_audio"}, images: 30, videos: 10, audios: 10, lowerResolution: true},
	"creatify-aurora":         {family: aurora, fields: []string{"resolution", "guidance_scale", "audio_guidance_scale"}},
	"creatify-aurora-2":       {family: aurora, fields: []string{"resolution"}},
}

// flowField sets one setting in a Flows body, under the name the API has it.
func flowField(body map[string]any, name string, v any) error {
	switch name {
	case "duration":
		n, ok := wholeNumber(v)
		if !ok {
			return refused("duration must be a whole number of seconds")
		}
		body["duration_secs"] = n
	case "seed":
		n, ok := wholeNumber(v)
		if !ok {
			return refused("seed must be a whole number")
		}
		body["seed"] = n
	case "guidance_scale", "audio_guidance_scale":
		f, _ := floatNumber(v)
		body[name] = f
	case "generate_audio", "enhance_prompt":
		b, _ := v.(bool)
		body[name] = b
	case "negative_prompt":
		if s := text(v); s != "" {
			body[name] = s
		}
	default:
		// A resolution such as 512 may come as a number; the API names it by
		// its text.
		body[name] = strings.TrimSpace(fmt.Sprint(v))
	}
	return nil
}

// flowSettings reads the settings of a run into body: the ones the model has,
// and refuses the rest.
func flowSettings(j jobs.Job, body map[string]any, fields []string) error {
	return settingsOf(j, map[string]bool{framesSetting: true, referencesParam: true}, func(name string, v any) error {
		if !slices.Contains(fields, name) {
			return refused("framy does not send %s to ElevenLabs for %s", name, j.Offer.ID)
		}
		return flowField(body, name, v)
	})
}

// imagePlan builds POST /v1/flows/image.
func imagePlan(j jobs.Job) (plan, error) {
	of := j.Offer
	spec, ok := imageModels[of.ProviderModelID]
	if !ok {
		return plan{}, refused("the offer %s names no picture model framy knows at ElevenLabs", j.OfferID)
	}
	if strings.TrimSpace(j.Prompt) == "" {
		return plan{}, refused("the prompt is empty")
	}
	if len(j.Inputs) > spec.images {
		return plan{}, refused("%s takes at most %d pictures, not %d", of.ID, spec.images, len(j.Inputs))
	}
	if p, ok := of.Params[referencesParam]; ok && p.Max != nil && len(j.Inputs) > int(*p.Max) {
		return plan{}, refused("%s takes at most %d pictures, not %d", of.ID, int(*p.Max), len(j.Inputs))
	}
	pl := plan{op: opImage, model: of.ProviderModelID, path: "/v1/flows/image"}
	body := map[string]any{"model_id": of.ProviderModelID, "prompt": j.Prompt}
	if err := flowSettings(j, body, spec.fields); err != nil {
		return plan{}, err
	}
	fr, err := frames(of, j.Settings[framesSetting])
	switch {
	case err != nil:
		return plan{}, err
	case len(fr) > 0:
		return plan{}, refused("%s takes no frame images", of.ID)
	}
	var images []any
	for i, in := range j.Inputs {
		if kindOf(in.ContentType) != "image" {
			return plan{}, refused("input %d is %q, and %s takes pictures", i+1, in.ContentType, of.ID)
		}
		images = append(images, pl.refer(i, "image"))
	}
	if len(images) > 0 {
		body["images"] = images
	}
	pl.json = body
	return pl, nil
}

// videoPlan builds POST /v1/flows/video.
func videoPlan(j jobs.Job) (plan, error) {
	of := j.Offer
	spec, ok := videoModels[of.ProviderModelID]
	if !ok {
		return plan{}, refused("the offer %s names no video model framy knows at ElevenLabs", j.OfferID)
	}
	pl := plan{op: opVideo, model: of.ProviderModelID, path: "/v1/flows/video"}
	body := map[string]any{"model_id": of.ProviderModelID}
	if err := flowSettings(j, body, spec.fields); err != nil {
		return plan{}, err
	}
	if spec.lowerResolution {
		if r, ok := body["resolution"].(string); ok {
			body["resolution"] = strings.ToLower(r)
		}
	}
	fr, err := frames(of, j.Settings[framesSetting])
	if err != nil {
		return plan{}, err
	}
	if len(fr) > len(j.Inputs) {
		return plan{}, refused("frame_images names %d frames, more than the %d attached files", len(fr), len(j.Inputs))
	}
	if spec.family == aurora {
		if len(fr) > 0 {
			return plan{}, refused("%s takes no frame images", of.ID)
		}
		return auroraPlan(j, pl, body)
	}
	if spec.family == veo && strings.TrimSpace(j.Prompt) == "" {
		return plan{}, refused("the prompt is empty")
	}
	if strings.TrimSpace(j.Prompt) == "" && len(j.Inputs) == 0 {
		return plan{}, refused("the prompt and attached media cannot both be empty")
	}
	body["prompt"] = j.Prompt
	var images, videos, audios []any
	for i, in := range j.Inputs {
		kind := kindOf(in.ContentType)
		if i < len(fr) {
			if kind != "image" {
				return plan{}, refused("frame %d is %q, not a picture", i+1, in.ContentType)
			}
			if fr[i] == "first_frame" {
				body["start_frame"] = pl.refer(i, kind)
			} else {
				body["end_frame"] = pl.refer(i, kind)
			}
			continue
		}
		switch {
		case kind == "image" && spec.family == veo:
			images = append(images, map[string]any{"image": pl.refer(i, kind), "role": "subject"})
		case kind == "image":
			images = append(images, pl.refer(i, kind))
		case kind == "video" && spec.videos > 0:
			videos = append(videos, pl.refer(i, kind))
		case kind == "audio" && spec.audios > 0:
			audios = append(audios, pl.refer(i, kind))
		default:
			return plan{}, refused("input %d is %q, which %s does not accept", i+1, in.ContentType, of.ID)
		}
	}
	switch {
	case len(images) > spec.images:
		return plan{}, refused("%s takes at most %d reference pictures, not %d", of.ID, spec.images, len(images))
	case len(videos) > spec.videos:
		return plan{}, refused("%s takes at most %d reference videos, not %d", of.ID, spec.videos, len(videos))
	case len(audios) > spec.audios:
		return plan{}, refused("%s takes at most %d reference sounds, not %d", of.ID, spec.audios, len(audios))
	case spec.family == veo && len(fr) > 0 && len(images) > 0:
		// Veo takes frames or reference pictures, never both.
		return plan{}, refused("%s does not mix frame images and reference pictures in one run", of.ID)
	}
	if len(images) > 0 {
		body["images"] = images
	}
	if len(videos) > 0 {
		body["videos"] = videos
	}
	if len(audios) > 0 {
		body["audios"] = audios
	}
	pl.json = body
	return pl, nil
}

// auroraPlan builds the lip-sync request: a portrait and the sound it speaks,
// and no prompt, which the model's request does not have.
func auroraPlan(j jobs.Job, pl plan, body map[string]any) (plan, error) {
	of := j.Offer
	if len(j.Inputs) != 2 {
		return plan{}, refused("%s takes a portrait and a sound, and the run has %d files", of.ID, len(j.Inputs))
	}
	for i, in := range j.Inputs {
		switch kind := kindOf(in.ContentType); {
		case kind == "image" && body["image"] == nil:
			body["image"] = pl.refer(i, kind)
		case kind == "audio" && body["audio"] == nil:
			body["audio"] = pl.refer(i, kind)
		default:
			return plan{}, refused("input %d is %q; %s takes one portrait and one sound", i+1, in.ContentType, of.ID)
		}
	}
	pl.json = body
	return pl, nil
}

// refs finds what names each file of the body: its bytes in base64 where it
// is small and the types allow, else its id as an asset the account keeps.
//
// uploaded holds the id of every asset kept, also when an error comes back,
// so the caller can delete what a failed run leaves in the person's account.
func (p *Provider) refs(ctx context.Context, base, key string, j jobs.Job, media []mediaSlot) (out map[int]map[string]any, uploaded []string, err error) {
	out = make(map[int]map[string]any, len(media))
	budget := inlineBudget
	for _, m := range media {
		in := j.Inputs[m.input]
		data, err := p.fetch(ctx, m.input, in)
		if err != nil {
			return nil, uploaded, err
		}
		ct := canonicalType(in.ContentType)
		if len(data) <= inlineMax && len(data) <= budget && slices.Contains(inlineTypes[m.kind], ct) {
			budget -= len(data)
			out[m.input] = map[string]any{"type": "inline_base64", "content_base64": base64.StdEncoding.EncodeToString(data), "mime_type": ct}
			continue
		}
		id, err := p.upload(ctx, base, key, m.input, ct, data)
		if err != nil {
			return nil, uploaded, err
		}
		uploaded = append(uploaded, id)
		out[m.input] = map[string]any{"type": "asset", "asset_id": id}
	}
	return out, uploaded, nil
}

// dropAssets deletes assets framy kept for a request that then failed, so a
// refused run does not fill the person's account. It is best effort: it runs
// when the run was cut short too, and what it cannot delete stays.
func (p *Provider) dropAssets(ctx context.Context, base, key string, ids []string) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			continue
		}
		req, err := jsonRequest(http.MethodDelete, "/v1/assets/"+url.PathEscape(id), nil)
		if err != nil {
			continue
		}
		_, _ = p.call(ctx, base, key, req, nil)
	}
}

// forFlow marks an ElevenLabs error as one of a Flows call, so that a 402 for
// the plan closes the Image & Video flows of the key (APIError.ClearsImageVideo)
// and a 402 of another endpoint does not.
func forFlow(err error) error {
	var ae *APIError
	if errors.As(err, &ae) {
		ae.forFlow = true
	}
	return err
}

// upload keeps a file in the account's assets and returns its id. The file is
// named for its place among the run's, never for the person's own name for it.
func (p *Provider) upload(ctx context.Context, base, key string, input int, contentType string, data []byte) (string, error) {
	name := fmt.Sprintf("framy-%d%s", input+1, extension(contentType))
	req, err := formRequest(http.MethodPost, "/v1/assets", []field{{"name", name}}, filePart{
		field: "asset", filename: name, contentType: contentType, data: data,
	})
	if err != nil {
		return "", err
	}
	var a struct {
		ID string `json:"asset_id"`
	}
	if _, err := p.call(ctx, base, key, req, &a); err != nil {
		return "", err
	}
	if !idPattern.MatchString(a.ID) {
		return "", &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("elevenlabs kept a file and named no asset id for it")}
	}
	return a.ID, nil
}

// startFlow sends the request of a picture or a video, and keeps the id of
// the generation that comes back.
func (p *Provider) startFlow(ctx context.Context, base, key string, j jobs.Job, pl plan) (jobs.Submission, error) {
	refs, uploaded, err := p.refs(ctx, base, key, j, pl.media)
	if err != nil {
		p.dropAssets(ctx, base, key, uploaded)
		return jobs.Submission{}, err
	}
	req, err := jsonRequest(http.MethodPost, pl.path, fill(pl.json, refs))
	if err != nil {
		p.dropAssets(ctx, base, key, uploaded)
		return jobs.Submission{}, err
	}
	var a struct {
		ID string `json:"id"`
	}
	if _, err := p.call(ctx, base, key, req, &a); err != nil {
		// A request that failed took nothing; the assets it would have used
		// are only clutter. A transport error may have gone through, so those
		// are left for the run's retry to use or ElevenLabs to keep.
		var pe *jobs.Error
		if errors.As(err, &pe) {
			p.dropAssets(ctx, base, key, uploaded)
		}
		return jobs.Submission{}, forFlow(err)
	}
	if !idPattern.MatchString(a.ID) {
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the request has no generation id; the run may have been submitted")}
	}
	prefix := "img:"
	if pl.op == opVideo {
		prefix = "vid:"
	}
	return jobs.Submission{ProviderJobID: prefix + a.ID}, nil
}

type flowStatus struct {
	Status        string `json:"status"`
	ContentURL    string `json:"content_url"`
	ContentType   string `json:"content_mime_type"`
	FailureReason string `json:"failure_reason"`
	ErrorMessage  string `json:"error_message"`
}

// pollFlow asks where a generation is. ElevenLabs does not charge a failed
// one, and reports no cost for a finished one, so the job keeps its estimate.
func (p *Provider) pollFlow(ctx context.Context, base, key, kind, id string) (jobs.Outcome, error) {
	which := "image"
	if kind == "vid" {
		which = "video"
	}
	req, _ := jsonRequest(http.MethodGet, "/v1/flows/"+which+"/"+url.PathEscape(id), nil)
	var st flowStatus
	if _, err := p.call(ctx, base, key, req, &st); err != nil {
		return jobs.Outcome{}, pollFailure(forFlow(err))
	}
	switch strings.ToLower(st.Status) {
	case "completed":
		u, ok := httpsURL(st.ContentURL)
		if !ok {
			return jobs.Outcome{Err: &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("ElevenLabs finished the generation without a usable link")}}, nil
		}
		ct := strings.TrimSpace(st.ContentType)
		if kindOf(ct) != which {
			ct = map[string]string{"image": "image/png", "video": "video/mp4"}[which]
		}
		return jobs.Outcome{Results: []jobs.Result{{ContentType: ct, URL: u}}}, nil
	case "failed":
		return jobs.Outcome{Err: failedError(st.FailureReason, st.ErrorMessage, key)}, nil
	}
	// pending and generating.
	return jobs.Outcome{Running: true}, nil
}
