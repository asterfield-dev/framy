// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/providers/answer"
)

// The statuses of a video request. The status table lists the first three;
// the documentation's poll loops test expired too.
const (
	videoPending = "pending"
	videoDone    = "done"
	videoFailed  = "failed"
	videoExpired = "expired"
)

// requestID is what a video's request id looks like (a UUID), loosely: the
// id goes into a path, so only a plain run of characters is taken.
var requestID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)

// videoAnswer is the answer of POST /v1/videos/* (the request id alone) and
// of GET /v1/videos/{id}.
type videoAnswer struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Video     *struct {
		URL string `json:"url"`
		// RespectModeration is false for a video moderation withheld; its
		// url is empty then, and the run is billed.
		RespectModeration *bool `json:"respect_moderation"`
	} `json:"video"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Usage *usage `json:"usage"`
}

// startVideo sends the paid request. The answer is the request's id, which
// the queue writes down before anything else happens.
func (p *Provider) startVideo(ctx context.Context, key string, c call) (jobs.Submission, error) {
	resp, err := p.send(ctx, key, http.MethodPost, c.path, c.body)
	if err != nil {
		return jobs.Submission{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return jobs.Submission{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	if err != nil {
		return jobs.Submission{}, readError(ctx, err, maxSmall)
	}
	var r videoAnswer
	if err := json.Unmarshal(data, &r); err != nil || !requestID.MatchString(r.RequestID) {
		// SpaceXSI probably took the request: do not send it again.
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer to the video request has no request id; the run may have been paid")}
	}
	return jobs.Submission{ProviderJobID: r.RequestID}, nil
}

// pollVideo asks where the video is. It costs nothing.
func (p *Provider) pollVideo(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	if !requestID.MatchString(j.ProviderJobID) {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable SpaceXSI request id")}
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Outcome{}, err
	}
	resp, err := p.send(ctx, key, http.MethodGet, "/videos/"+url.PathEscape(j.ProviderJobID), nil)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	switch {
	case resp.StatusCode == http.StatusAccepted:
		// Still being made.
		return jobs.Outcome{Running: true}, nil
	case resp.StatusCode != http.StatusOK:
		pe := statusError(resp.StatusCode, resp.Header, data, key)
		if pe.Class == jobs.Refused || pe.Class == jobs.Moderation {
			// A 404 or a 400 on a GET is no verdict on a run that may be
			// paid and finishing: ask again, and let the hour's deadline
			// end it.
			return jobs.Outcome{}, fmt.Errorf("poll the video: %w", pe.Err)
		}
		return jobs.Outcome{}, pe
	case err != nil:
		return jobs.Outcome{}, readError(ctx, err, maxSmall)
	}
	var r videoAnswer
	if err := json.Unmarshal(data, &r); err != nil {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the video's status cannot be read")}
	}
	return videoOutcome(r, key), nil
}

// videoOutcome reads a video's status. A status it does not know is taken
// for a run still going: the queue gives up on it after an hour.
func videoOutcome(r videoAnswer, key string) jobs.Outcome {
	var out jobs.Outcome
	switch r.Status {
	case videoDone:
		out.CostUSD = r.Usage.cost()
		switch v := r.Video; {
		case v != nil && v.RespectModeration != nil && !*v.RespectModeration:
			// Billed, and withheld.
			out.Err = &jobs.Error{Class: jobs.Moderation, Err: errors.New("spacexsi withheld the video under its usage guidelines")}
		case v == nil || v.URL == "":
			out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("spacexsi finished the video and sent no link to it")}
		case !fetchable(v.URL):
			// Never the link itself in an error: it opens the video.
			out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("spacexsi finished the video with a link that is not https")}
		default:
			out.Results = []jobs.Result{{ContentType: "video/mp4", URL: v.URL}}
		}
	case videoFailed:
		// SpaceXSI may bill what a run used before it failed.
		out.CostUSD = r.Usage.cost()
		code, msg := "", ""
		if r.Error != nil {
			code, msg = r.Error.Code, r.Error.Message
		}
		out.Err = failedError(code, msg, key)
	case videoExpired:
		out.Err = &jobs.Error{Class: jobs.Timeout, Err: errors.New("spacexsi let the video request expire")}
	default:
		out.Running = true
	}
	return out
}

// fetchable: an https link with a host, which the Sink downloads through
// the dialer that refuses private addresses.
func fetchable(link string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// imagesAnswer is the answer of both image endpoints, but for its pictures,
// which are read one at a time (answer.Each).
type imagesAnswer struct {
	Usage *usage `json:"usage"`
}

// picture is one element of the answer's data.
type picture struct {
	B64JSON  answer.Base64 `json:"b64_json"`
	URL      string        `json:"url"`
	MimeType string        `json:"mime_type"`
	// RespectModeration is false for a picture moderation withheld. The
	// API's reference has it on a video only and SpaceXSI's SDK on a
	// picture too, so it is read where it comes.
	RespectModeration *bool `json:"respect_moderation"`
}

// image makes the pictures, which come in the answer.
func (p *Provider) image(ctx context.Context, key string, c call) (jobs.Outcome, error) {
	resp, err := p.send(ctx, key, http.MethodPost, c.path, c.body)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	limited := http.MaxBytesReader(nil, resp.Body, p.cfg.MaxResponse)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(limited, maxSmall))
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	var a imagesAnswer
	var pictures []picture
	err = answer.Each(limited, "data", func(dec *json.Decoder) error {
		var pic picture
		if err := dec.Decode(&pic); err != nil {
			return err
		}
		pictures = append(pictures, pic)
		return nil
	}, &a)
	if err != nil {
		// The run was likely paid, so this is not tried again.
		return jobs.Outcome{}, readError(ctx, err, p.cfg.MaxResponse)
	}
	out := jobs.Outcome{CostUSD: a.Usage.cost()}
	withheld := 0
	for i, pic := range pictures {
		res, err := result(pic)
		switch {
		case pic.RespectModeration != nil && !*pic.RespectModeration:
			withheld++
		case err != nil:
			// The run is billed in full: a picture that came broken does
			// not take the others with it.
			if out.Lost == nil {
				out.Lost = fmt.Errorf("picture %d of the answer: %w", i+1, err)
			}
		default:
			out.Results = append(out.Results, res)
		}
	}
	switch {
	case len(out.Results) > 0 && withheld > 0 && out.Lost == nil:
		out.Lost = fmt.Errorf("spacexsi withheld %d of the pictures under its usage guidelines", withheld)
	case len(out.Results) > 0:
	case withheld > 0:
		out.Err, out.Lost = &jobs.Error{Class: jobs.Moderation, Err: errors.New("spacexsi withheld the pictures under its usage guidelines")}, nil
	case out.Lost != nil:
		out.Err, out.Lost = &jobs.Error{Class: jobs.ProviderFailed, Err: out.Lost}, nil
	default:
		out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("spacexsi answered with no picture")}
	}
	return out, nil
}

// result is one picture of the answer: its bytes, or a link when SpaceXSI
// sent one in their place. The bytes say what they are; mime_type names
// them when they do not.
func result(pic picture) (jobs.Result, error) {
	mimeType := pic.MimeType
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/jpeg"
	}
	switch {
	case pic.B64JSON.Err != nil:
		return jobs.Result{}, pic.B64JSON.Err
	case len(pic.B64JSON.Data) > 0:
		data := pic.B64JSON.Data
		if ct := http.DetectContentType(data); strings.HasPrefix(ct, "image/") {
			mimeType = ct
		}
		return jobs.Result{ContentType: mimeType, Data: data}, nil
	case pic.URL != "" && fetchable(pic.URL):
		return jobs.Result{ContentType: mimeType, URL: pic.URL}, nil
	case pic.URL != "":
		return jobs.Result{}, errors.New("a link that is not https")
	}
	return jobs.Result{}, errors.New("an empty picture")
}
