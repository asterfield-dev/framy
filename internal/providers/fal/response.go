// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"path"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// file is fal's File: a link on its CDN and what it holds.
type file struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
}

// layer is a layer of a picture split into layers: a file, or a file under
// image, as endpoints write it.
type layer struct {
	file
	Image *file `json:"image"`
}

func (l layer) link() file {
	if l.URL == "" && l.Image != nil {
		return *l.Image
	}
	return l.file
}

// result is the part of a model's output framy reads. Models name their
// files in a few ways; every one of them is here.
type result struct {
	Images    []file  `json:"images"`
	Image     *file   `json:"image"`
	Video     *file   `json:"video"`
	Audio     *file   `json:"audio"`
	AudioFile *file   `json:"audio_file"`
	AudioURL  any     `json:"audio_url"`
	Layers    []layer `json:"layers"`
	// Stems are the tracks of a sound taken apart.
	Stems []struct {
		Audio file `json:"audio"`
	} `json:"stems"`
	// SVG is the layered SVG of Nano Banana 3's SVG Layering, which comes
	// beside a PNG preview framy leaves out.
	SVG *file `json:"svg"`
	// HasNSFW is fal's safety checker's word on each picture, where the
	// model runs it: a flagged picture comes back black.
	HasNSFW []bool `json:"has_nsfw_concepts"`
}

// outcomeOf reads a finished run's result into the files framy keeps. A
// file whose link framy will not fetch is left out and named in Lost; a
// run with no file left fails as the provider's.
func outcomeOf(data []byte, spec offerSpec, kind catalog.Kind) jobs.Outcome {
	var r result
	if err := json.Unmarshal(data, &r); err != nil {
		return jobs.Outcome{Err: &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("fal.ai finished the run and its result cannot be read")}}
	}
	out := spec.Output
	if out == "" {
		out = outputKind(kind)
	}
	var files []file
	var want string
	var hidden int
	switch out {
	case outImage:
		want = "image"
		for i, f := range r.Images {
			// fal's safety checker sends a flagged picture black.
			if i < len(r.HasNSFW) && r.HasNSFW[i] {
				hidden++
				continue
			}
			files = append(files, f)
		}
		if r.Image != nil {
			files = append(files, *r.Image)
		}
		if r.SVG != nil {
			files = append(files, *r.SVG)
		}
		// A layered picture is its base picture and its layers; layers alone
		// are the result where nothing else came.
		if spec.IncludeLayers || len(files) == 0 && hidden == 0 {
			for _, l := range r.Layers {
				files = append(files, l.link())
			}
		}
	case outVideo:
		want = "video"
		if r.Video != nil {
			files = append(files, *r.Video)
		}
	case outSpeech:
		want = "audio"
		switch {
		case r.Audio != nil:
			files = append(files, *r.Audio)
		case r.AudioFile != nil:
			files = append(files, *r.AudioFile)
		case len(r.Stems) > 0:
			for _, s := range r.Stems {
				files = append(files, s.Audio)
			}
		default:
			switch a := r.AudioURL.(type) {
			case string:
				files = append(files, file{URL: a})
			case map[string]any:
				u, _ := a["url"].(string)
				ct, _ := a["content_type"].(string)
				files = append(files, file{URL: u, ContentType: ct})
			}
		}
	}
	var o jobs.Outcome
	var lost []error
	seenURL := map[string]bool{}
	for i, f := range files {
		if u := strings.TrimSpace(f.URL); u != "" {
			if seenURL[u] {
				continue
			}
			seenURL[u] = true
		}
		res, err := resultOf(f, want)
		if err != nil {
			lost = append(lost, fmt.Errorf("file %d: %w", i+1, err))
			continue
		}
		o.Results = append(o.Results, res)
	}
	if hidden > 0 {
		lost = append(lost, fmt.Errorf("fal.ai's safety checker blacked out %d of the pictures", hidden))
	}
	o.Lost = errors.Join(lost...)
	switch {
	case len(o.Results) > 0:
	case hidden > 0:
		o.Err = &jobs.Error{Class: jobs.Moderation, Err: &APIError{Type: "content_policy_violation", Message: "fal.ai's safety checker flagged the result", noBody: true}}
	case len(lost) > 0:
		o.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("fal.ai finished the run with no file framy can fetch")}
	default:
		o.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("fal.ai finished the run with no file")}
	}
	return o
}

// resultOf turns a file of the result into one the Sink fetches. Only an
// https link with no credentials in it is taken; the Sink's client refuses
// private addresses.
func resultOf(f file, want string) (jobs.Result, error) {
	u, err := url.Parse(strings.TrimSpace(f.URL))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return jobs.Result{}, errors.New("not an https link")
	}
	return jobs.Result{ContentType: contentType(f.ContentType, u.Path, want), URL: u.String()}, nil
}

// contentType is the file's type: fal's word when it is of the kind the
// run makes, else the link's extension, else the kind's usual one.
func contentType(given, linkPath, want string) string {
	if t, _, err := mime.ParseMediaType(given); err == nil && strings.HasPrefix(t, want+"/") {
		return t
	}
	if t, ok := byExtension[strings.ToLower(path.Ext(linkPath))]; ok && strings.HasPrefix(t, want+"/") {
		return t
	}
	switch want {
	case "video":
		return "video/mp4"
	case "audio":
		return "audio/mpeg"
	}
	return "image/png"
}

var byExtension = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".svg": "image/svg+xml",
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".flac": "audio/flac", ".m4a": "audio/mp4",
}
