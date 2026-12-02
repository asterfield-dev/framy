// SPDX-License-Identifier: Apache-2.0

// Package xai runs generations on a person's own SpaceXSI key, through the
// API at api.x.ai that kept xAI's name (docs/design.md, Jobs). An image is
// one call that answers with the pictures: POST /v1/images/generations for a
// prompt, /v1/images/edits when the run takes pictures. A video runs in the
// background: POST /v1/videos/generations (or /edits, /extensions for video
// 1.0's editor and extender) answers with a request id, and GET
// /v1/videos/{id} says where it is. SpaceXSI sends no webhook, so the queue
// asks every 30 s.
//
// The files of a run go as the links the queue gives (presigned, an hour for
// a video) or as data URLs; SpaceXSI fetches them itself. A finished video is
// a link on vidgen.x.ai that needs no key, which the queue's Sink downloads
// through the dialer that refuses private addresses.
//
// A voice is one call too: POST /v1/tts answers with the audio. SpaceXSI
// reports no cost for it, so the run's cost is framy's own sum, the
// characters of the text at $15 a million (speech.go).
//
// What a run cost is SpaceXSI's own figure, usage.cost_in_usd_ticks, at
// 10^10 ticks to the dollar. A run moderation stopped is billed too, and its
// cost is kept.
package xai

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
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// DefaultBase is SpaceXSI's API.
const DefaultBase = "https://api.x.ai/v1"

// DefaultMaxResponse bounds an image's answer: up to ten pictures of 2K in
// base64.
const DefaultMaxResponse = 256 << 20

// maxSpeechResponse bounds a voice's answer, the audio itself or its base64.
// The container has 1 GiB for four workers (docs/design.md, Workers), and a
// voice is read into memory once: the longest text at the slowest pace in
// MP3 is under this, and in WAV the text is cut short before it is sent
// (maxWAVChars).
const maxSpeechResponse = 128 << 20

// maxSmall bounds an answer that is only JSON about a run: a video's
// request id, its status, an error.
const maxSmall = 1 << 20

// Config is how the adapter reaches SpaceXSI.
type Config struct {
	// Base is the API root, DefaultBase when empty.
	Base string
	// HTTP makes the calls. The queue's context bounds each one, so the
	// client needs no timeout of its own.
	HTTP      *http.Client
	UserAgent string
	// Key returns the person's SpaceXSI key for the job. An *jobs.Error
	// keeps its class; any other error fails the job as internal. The key
	// never reaches a log or an error.
	Key func(ctx context.Context, j jobs.Job) (string, error)
	// MaxResponse bounds an image's answer, DefaultMaxResponse when zero.
	MaxResponse int64
}

// Provider is the SpaceXSI adapter of the job queue.
type Provider struct {
	cfg Config
}

// New builds the adapter.
func New(cfg Config) *Provider {
	cfg.Base = strings.TrimRight(cfg.Base, "/")
	if cfg.Base == "" {
		cfg.Base = DefaultBase
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	if cfg.MaxResponse <= 0 {
		cfg.MaxResponse = DefaultMaxResponse
	}
	return &Provider{cfg: cfg}
}

// Submit runs an image or a voice, or starts a video. Everything framy can check is
// checked before the key is asked for, so a run refused for its settings
// costs nothing.
func (p *Provider) Submit(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	if j.Kind != catalog.Image && j.Kind != catalog.Video && j.Kind != catalog.Speech {
		return jobs.Submission{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("framy cannot run a SpaceXSI %s", j.Kind)}
	}
	c, err := requestFor(j)
	if err != nil {
		return jobs.Submission{}, err
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	if j.Kind == catalog.Video {
		return p.startVideo(ctx, key, c)
	}
	var out jobs.Outcome
	if j.Kind == catalog.Speech {
		out, err = p.speech(ctx, key, c)
	} else {
		out, err = p.image(ctx, key, c)
	}
	if err != nil {
		return jobs.Submission{}, err
	}
	return jobs.Submission{Outcome: &out}, nil
}

// Poll asks about a video. An image is never polled: Submit returns it.
func (p *Provider) Poll(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	if j.Kind != catalog.Video {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("SpaceXSI %s runs are not polled", j.Kind)}
	}
	return p.pollVideo(ctx, j)
}

func (p *Provider) key(ctx context.Context, j jobs.Job) (string, error) {
	if p.cfg.Key == nil {
		return "", &jobs.Error{Class: jobs.Key, Err: errors.New("no SpaceXSI key is configured")}
	}
	key, err := p.cfg.Key(ctx, j)
	var pe *jobs.Error
	switch {
	case errors.As(err, &pe):
		return "", pe
	case err != nil:
		return "", &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("find the key: %w", err)}
	case key == "":
		return "", &jobs.Error{Class: jobs.Key, Err: errors.New("no SpaceXSI key pays for this job")}
	}
	return key, nil
}

// send makes a call with the key. The key goes in a header, never in the
// URL, which logs keep. The caller reads and closes the answer.
func (p *Provider) send(ctx context.Context, key, method, path string, body any) (*http.Response, error) {
	return p.sendAccepting(ctx, key, method, path, body, "application/json")
}

// sendAccepting is send with the Accept header of the call: a voice answers
// with the audio, which JSON alone does not ask for.
func (p *Provider) sendAccepting(ctx context.Context, key, method, path string, body any, accept string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, &jobs.Error{Class: jobs.Internal, Err: err}
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.cfg.Base+path, rd)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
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
		return &jobs.Error{Class: jobs.Unavailable, Err: fmt.Errorf("reach spacexsi: %w", err)}
	}
	return fmt.Errorf("call spacexsi: %w", err)
}

// readError reads a body that broke off. Cut short by the deadline or a
// stop, it is left to the queue, which reads the context.
func readError(ctx context.Context, err error, limit int64) error {
	if ctx.Err() != nil {
		return fmt.Errorf("read the answer of spacexsi: %w", err)
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		err = fmt.Errorf("the answer is larger than %d MiB", limit>>20)
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the answer of spacexsi: %w", err)}
}

// ticksPerUSD is SpaceXSI's unit of cost: "1 USD = 10^10 ticks", so 400000000
// ticks are $0.04.
const ticksPerUSD = 1e10

// usage is the usage object of an answer: the exact charge, in ticks.
type usage struct {
	CostInUSDTicks *ticks `json:"cost_in_usd_ticks"`
}

// ticks is a count of ticks: a JSON integer, or a string of digits as protobuf
// writes an int64. Anything else (1.5, 4e8, a negative number, other words)
// is read as no figure and not as an error: by then the run has been paid for,
// and a figure that cannot be read must not cost the person the result.
// The run keeps its labelled estimate.
type ticks struct {
	n  int64
	ok bool
}

func (t *ticks) UnmarshalJSON(raw []byte) error {
	s := strings.Trim(string(raw), `"`)
	*t = ticks{}
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*t = ticks{n: n, ok: true}
	}
	return nil
}

// cost is the charge in dollars, nil when the answer gives none. A tick count
// is an integer below 2^53 for any charge under $900,000, so it converts
// exactly, and the one division is rounded to the nearest float64: the
// float that strconv reads the same decimal as, so nothing is rounded
// down to a lower figure.
func (u *usage) cost() *float64 {
	if u == nil || u.CostInUSDTicks == nil || !u.CostInUSDTicks.ok {
		return nil
	}
	usd := float64(u.CostInUSDTicks.n) / ticksPerUSD
	return &usd
}
