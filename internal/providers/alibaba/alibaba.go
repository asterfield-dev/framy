// SPDX-License-Identifier: Apache-2.0

// Package alibaba runs generations on a person's own Alibaba Cloud Model
// Studio Token Plan key (https://token-plan.<region>.maas.aliyuncs.com,
// docs/design.md, Providers and keys).
//
// An image is one call that answers with OSS links: POST
// /api/v1/services/aigc/multimodal-generation/generation for
// qwen-image-3.0-pro, wan2.7-image and wan2.7-image-pro. A video runs in the
// background: POST /api/v1/services/aigc/video-generation/video-synthesis
// with X-DashScope-Async: enable answers with a task_id, and GET
// /api/v1/tasks/{task_id} says where it is. A voice is one call too: POST
// /api/v1/services/audio/tts/SpeechSynthesizer answers with an OSS link.
//
// Token Plan bills subscription credits and reports standard DashScope usage
// units (images, video seconds and resolution, characters) rather than
// dollars. The adapter computes the reference USD cost from Alibaba
// International's published rates (catalog/alibaba.yaml) using the reported
// usage so estimates and post-run figures stay consistent.
package alibaba

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
)

// DefaultMaxResponse bounds a JSON response envelope from DashScope. Results
// come as signed OSS URLs rather than inline base64 blobs, so 16 MiB is plenty.
const DefaultMaxResponse = 16 << 20

// maxSmall bounds an async submission, poll or error JSON response.
const maxSmall = 1 << 20

// Config is how the adapter reaches Alibaba Cloud Model Studio Token Plan.
type Config struct {
	// Base overrides the Token Plan regional URL (for tests). When empty,
	// each job uses https://token-plan.<region>.maas.aliyuncs.com from Key.
	Base string
	// HTTP makes the calls. The queue's context bounds each one, so the
	// client needs no timeout of its own.
	HTTP      *http.Client
	UserAgent string
	// Key returns the person's Token Plan key and region for the job. An
	// *jobs.Error keeps its class; any other error fails the job as internal.
	// The key never reaches a log or an error.
	Key func(ctx context.Context, j jobs.Job) (key, region string, err error)
	// MaxResponse bounds a JSON response envelope, DefaultMaxResponse when 0.
	MaxResponse int64
}

// Provider is the Alibaba Token Plan adapter of the job queue.
type Provider struct {
	cfg Config
}

// New builds the adapter.
func New(cfg Config) *Provider {
	cfg.Base = strings.TrimRight(cfg.Base, "/")
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	if cfg.MaxResponse <= 0 {
		cfg.MaxResponse = DefaultMaxResponse
	}
	return &Provider{cfg: cfg}
}

// Submit runs an image or a voice, or starts a video. Everything framy can
// check is checked before the key is asked for, so a run refused for its
// settings costs nothing.
func (p *Provider) Submit(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	if j.Kind != catalog.Image && j.Kind != catalog.Video && j.Kind != catalog.Speech {
		return jobs.Submission{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("framy cannot run an Alibaba Token Plan %s", j.Kind)}
	}
	c, err := requestFor(j)
	if err != nil {
		return jobs.Submission{}, err
	}
	key, base, err := p.creds(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	if j.Kind == catalog.Video {
		return p.startVideo(ctx, base, key, c)
	}
	var out jobs.Outcome
	if j.Kind == catalog.Speech {
		out, err = p.speech(ctx, base, key, c, j.Prompt)
	} else {
		out, err = p.image(ctx, base, key, c)
	}
	if err != nil {
		return jobs.Submission{}, err
	}
	return jobs.Submission{Outcome: &out}, nil
}

// Poll asks about a video. Images and speech are answered synchronously by Submit.
func (p *Provider) Poll(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	if j.Kind != catalog.Video {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("Alibaba Token Plan %s runs are not polled", j.Kind)}
	}
	return p.pollVideo(ctx, j)
}

func (p *Provider) creds(ctx context.Context, j jobs.Job) (key, base string, err error) {
	if p.cfg.Key == nil {
		return "", "", &jobs.Error{Class: jobs.Key, Err: errors.New("no Alibaba Token Plan key is configured")}
	}
	key, region, err := p.cfg.Key(ctx, j)
	var pe *jobs.Error
	switch {
	case errors.As(err, &pe):
		return "", "", pe
	case err != nil:
		return "", "", &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("find the key: %w", err)}
	case key == "":
		return "", "", &jobs.Error{Class: jobs.Key, Err: errors.New("no Alibaba Token Plan key pays for this job")}
	}
	if p.cfg.Base != "" {
		return key, p.cfg.Base, nil
	}
	if region == "" {
		return "", "", &jobs.Error{Class: jobs.Key, Err: errors.New("Alibaba Token Plan key has no detected region; recheck the key in settings")}
	}
	base = keys.AlibabaTokenPlanBase(region)
	if base == "" {
		return "", "", &jobs.Error{Class: jobs.Key, Err: fmt.Errorf("unknown Alibaba Token Plan region %q", region)}
	}
	return key, base, nil
}

// send makes a call with the key. The key goes in the Authorization header,
// never in the URL.
func (p *Provider) send(ctx context.Context, base, key, method, path string, body any, async bool) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, &jobs.Error{Class: jobs.Internal, Err: err}
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if async {
		req.Header.Set("X-DashScope-Async", "enable")
	}
	if p.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", p.cfg.UserAgent)
	}
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	return resp, nil
}

// image calls POST /api/v1/services/aigc/multimodal-generation/generation and
// collects the signed OSS image URLs and usage.
func (p *Provider) image(ctx context.Context, base, key string, c call) (jobs.Outcome, error) {
	resp, err := p.send(ctx, base, key, http.MethodPost, c.path, c.body, false)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, p.cfg.MaxResponse))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	if err != nil {
		return jobs.Outcome{}, readError(ctx, err, p.cfg.MaxResponse)
	}
	var ans imageAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the image answer cannot be read")}
	}
	if ans.Code != "" {
		return jobs.Outcome{}, apiBodyError(resp.StatusCode, ans.Code, ans.Message, key)
	}
	var results []jobs.Result
	var lost error
	for _, ch := range ans.Output.Choices {
		for _, item := range ch.Message.Content {
			if item.Image == "" {
				continue
			}
			u, ok := safeAlibabaURL(item.Image)
			if !ok {
				if lost == nil {
					lost = errors.New("an image link from Alibaba was not usable")
				}
				continue
			}
			results = append(results, jobs.Result{ContentType: "image/png", URL: u})
		}
	}
	if len(results) == 0 {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("Alibaba returned no images")}
	}
	cost := imageCost(c.model, ans.Usage, len(results), c.inputImages, c.resolution)
	return jobs.Outcome{Results: results, CostUSD: cost, Lost: lost}, nil
}

type imageAnswer struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Output  struct {
		Choices []struct {
			Message struct {
				Content []struct {
					Type  string `json:"type"`
					Image string `json:"image"`
				} `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	} `json:"output"`
	Usage *imageUsage `json:"usage"`
}

type imageUsage struct {
	OutputHeight     int    `json:"output_height"`
	OutputWidth      int    `json:"output_width"`
	InputImageCount  int    `json:"input_image_count"`
	OutputImageCount int    `json:"output_image_count"`
	OutputImageType  string `json:"output_image_type"`
	ImageCount       int    `json:"image_count"`
}

// imageCost computes the reference USD cost from DashScope usage at Alibaba
// International's published rates (catalog/alibaba.yaml).
func imageCost(model string, u *imageUsage, produced, inputs int, res string) *float64 {
	outCount := produced
	inCount := inputs
	is2K := strings.EqualFold(res, "2K")
	if u != nil {
		if u.OutputImageCount > 0 {
			outCount = u.OutputImageCount
		} else if u.ImageCount > 0 {
			outCount = u.ImageCount
		}
		if u.InputImageCount > 0 {
			inCount = u.InputImageCount
		}
		if strings.Contains(strings.ToLower(u.OutputImageType), "2k") {
			is2K = true
		} else if strings.Contains(strings.ToLower(u.OutputImageType), "1k") {
			is2K = false
		} else if u.OutputWidth > 0 && u.OutputHeight > 0 && u.OutputWidth*u.OutputHeight > 1_600_000 {
			is2K = true
		}
	}
	var usd float64
	switch model {
	case modelQwenImage3Pro:
		perOut := 0.04
		if is2K {
			perOut = 0.075
		}
		usd = float64(outCount)*perOut + float64(inCount)*0.003
	case modelWan27Image:
		usd = float64(outCount) * 0.03
	case modelWan27ImagePro:
		usd = float64(outCount) * 0.075
	default:
		return nil
	}
	return &usd
}

// safeAlibabaURL ensures a result link is HTTPS for safehttp. DashScope's
// SpeechSynthesizer returns http:// signed OSS links on *.aliyuncs.com whose
// signature works identically over https:// (verified 5 December 2026).
func safeAlibabaURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	if u.Scheme == "http" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".aliyuncs.com") && u.Port() == "" {
		u.Scheme = "https"
	}
	if u.Scheme != "https" {
		return "", false
	}
	return u.String(), true
}

// transportError reads a failed call. A connection that was never made sent
// nothing, so it is safe to try again; anything later may have been paid,
// and a deadline or a stop is left to the queue.
func transportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	var dns *net.DNSError
	if errors.As(err, &op) && op.Op == "dial" || errors.As(err, &dns) {
		return &jobs.Error{Class: jobs.Unavailable, Err: fmt.Errorf("reach alibaba: %w", err)}
	}
	return fmt.Errorf("call alibaba: %w", err)
}

// readError reads a body that broke off. Cut short by the deadline or a stop,
// it is left to the queue, which reads the context.
func readError(ctx context.Context, err error, limit int64) error {
	if ctx.Err() != nil {
		return fmt.Errorf("read the answer of alibaba: %w", err)
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		err = fmt.Errorf("the answer is larger than %d MiB", limit>>20)
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the answer of alibaba: %w", err)}
}
