// SPDX-License-Identifier: Apache-2.0

// Package elevenlabs runs generations on a person's own ElevenLabs key, at
// api.elevenlabs.io or the isolated host of an Enterprise data residency
// (docs/design.md, Providers and keys). The key goes in the xi-api-key
// header, never in a URL.
//
// A voice is one call that answers with the audio: POST
// /v1/text-to-speech/{voice_id} for one speaker, POST /v1/text-to-dialogue
// when the run has a second voice, and the voice tools, POST
// /v1/voice-changer/{voice_id} and POST /v1/audio-isolation, which take the
// person's clip. Dubbing runs in the background: POST /v1/dubbing/project
// answers with a project, and GET /v1/dubbing/project/{id}/language/{id} says
// where its language is. Pictures and videos run in the background too, on
// the Flows of a Pro plan or above: POST /v1/flows/image and /v1/flows/video
// answer with a generation id, and GET /v1/flows/{image,video}/{id} says where
// it is. The id the queue keeps says which of them to ask: "dub:", "img:" and
// "vid:" and the ids after it.
//
// ElevenLabs bills credits on a plan, so the adapter reports a cost only
// where it is a sum framy can make exactly: the characters of a voice, and the
// seconds of a dubbing, at the rates of catalog/elevenlabs.yaml. Flows and the
// voice tools report no figure, so their cost stays nil and the job keeps its
// estimate, which is labelled as one.
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
)

// DefaultMaxResponse bounds the audio a voice run answers with: an hour of
// WAV at 24 kHz is some 170 MB, and the longest text at the slowest pace in
// MP3 is far under this. The container has 1 GiB for four workers, and the
// audio is read into memory once.
const DefaultMaxResponse = 64 << 20

const (
	// maxSmall bounds an answer that is only JSON about a run: a generation's
	// id, its status, an error.
	maxSmall = 1 << 20
	// maxInput bounds a file of the person's that framy fetches to send on:
	// a video to dub is at most 200 MB (catalog/overlay.yaml).
	maxInput = 256 << 20
)

// Config is how the adapter reaches ElevenLabs.
type Config struct {
	// Base overrides the API root (for tests). When empty, each job uses
	// keys.ElevenLabsBase of the region its key was found in.
	Base string
	// HTTP makes the calls. The queue's context bounds each one, so the
	// client needs no timeout of its own. It also fetches the person's files
	// from their presigned links, and never sends the key to them.
	HTTP      *http.Client
	UserAgent string
	// Key returns the person's ElevenLabs key and its region for the job. An
	// *jobs.Error keeps its class; any other error fails the job as internal.
	// The key never reaches a log or an error.
	Key func(ctx context.Context, j jobs.Job) (key, region string, err error)
	// MaxResponse bounds the audio of an answer, DefaultMaxResponse when 0.
	MaxResponse int64
}

// Provider is the ElevenLabs adapter of the job queue.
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

// Submit runs a voice, or starts a dubbing, a picture or a video. Everything
// framy can check is checked before the key is asked for and before a file is
// fetched, so a run refused for its settings costs nothing.
func (p *Provider) Submit(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	var pl plan
	var err error
	switch j.Kind {
	case catalog.Speech:
		pl, err = speechPlan(j)
	case catalog.Image:
		pl, err = imagePlan(j)
	case catalog.Video:
		pl, err = videoPlan(j)
	default:
		return jobs.Submission{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("framy cannot run an ElevenLabs %s", j.Kind)}
	}
	if err != nil {
		return jobs.Submission{}, err
	}
	key, base, err := p.creds(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	switch pl.op {
	case opSpeak:
		return p.speak(ctx, base, key, pl)
	case opConvert, opIsolate:
		return p.convert(ctx, base, key, j, pl)
	case opDub:
		return p.startDub(ctx, base, key, j, pl)
	default:
		return p.startFlow(ctx, base, key, j, pl)
	}
}

// Poll asks about a run Submit started: a dubbing, a picture or a video. A
// voice is answered by Submit and never polled. It costs nothing.
func (p *Provider) Poll(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	kind, rest, ok := strings.Cut(j.ProviderJobID, ":")
	if !ok {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable ElevenLabs id")}
	}
	var dub dubID
	var flow string
	switch kind {
	case "dub":
		var err error
		if dub, err = parseDubID(rest); err != nil {
			return jobs.Outcome{}, err
		}
	case "img", "vid":
		if !idPattern.MatchString(rest) {
			return jobs.Outcome{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable ElevenLabs generation id")}
		}
		flow = rest
	default:
		return jobs.Outcome{}, &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable ElevenLabs id")}
	}
	key, base, err := p.creds(ctx, j)
	if err != nil {
		return jobs.Outcome{}, err
	}
	if kind == "dub" {
		return p.pollDub(ctx, base, key, j, dub)
	}
	return p.pollFlow(ctx, base, key, kind, flow)
}

// creds finds the key of the job and the root of the API it belongs to.
func (p *Provider) creds(ctx context.Context, j jobs.Job) (key, base string, err error) {
	if p.cfg.Key == nil {
		return "", "", &jobs.Error{Class: jobs.Key, Err: errors.New("no ElevenLabs key is configured")}
	}
	key, region, err := p.cfg.Key(ctx, j)
	var pe *jobs.Error
	switch {
	case errors.As(err, &pe):
		return "", "", pe
	case err != nil:
		return "", "", &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("find the key: %w", err)}
	case key == "":
		return "", "", &jobs.Error{Class: jobs.Key, Err: errors.New("no ElevenLabs key pays for this job")}
	}
	base, err = p.root(region)
	return key, base, err
}

// root is the API root of a region: the override of Config, or the host of the
// region the key was found in.
func (p *Provider) root(region string) (string, error) {
	if p.cfg.Base != "" {
		return p.cfg.Base, nil
	}
	base := keys.ElevenLabsBase(region)
	if base == "" {
		return "", &jobs.Error{Class: jobs.Key, Err: fmt.Errorf("unknown ElevenLabs region %q", region)}
	}
	return base, nil
}

// request is one call: the body is held in memory or streamed from two
// pieces, so a file of the person's is never copied into a second buffer.
type request struct {
	method      string
	path        string
	contentType string
	body        io.Reader
	length      int64
	// accept is what the answer is asked to be.
	accept string
}

func jsonRequest(method, path string, body any) (request, error) {
	r := request{method: method, path: path, accept: "application/json"}
	if body == nil {
		return r, nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return request{}, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	r.contentType, r.body, r.length = "application/json", bytes.NewReader(raw), int64(len(raw))
	return r, nil
}

// field is a text field of a multipart form.
type field struct{ name, value string }

// filePart is the one file of a multipart form: its field, its name and type,
// and its bytes. It goes last, so the form is its head, the bytes and its tail.
type filePart struct {
	field       string
	filename    string
	contentType string
	data        []byte
}

// formRequest builds a multipart/form-data call with text fields and one file.
func formRequest(method, path string, fields []field, f filePart) (request, error) {
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	for _, fl := range fields {
		if err := mw.WriteField(fl.name, fl.value); err != nil {
			return request{}, &jobs.Error{Class: jobs.Internal, Err: err}
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, quoteForm(f.field), quoteForm(f.filename)))
	ct := f.contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	if _, err := mw.CreatePart(h); err != nil {
		return request{}, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	tail := []byte("\r\n--" + mw.Boundary() + "--\r\n")
	return request{
		method:      method,
		path:        path,
		contentType: mw.FormDataContentType(),
		body:        io.MultiReader(&head, bytes.NewReader(f.data), bytes.NewReader(tail)),
		length:      int64(head.Len()) + int64(len(f.data)) + int64(len(tail)),
		accept:      "application/json",
	}, nil
}

var formQuoter = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "", "\n", "")

func quoteForm(s string) string { return formQuoter.Replace(s) }

// send makes a call with the key. The key goes in the xi-api-key header,
// never in the URL.
func (p *Provider) send(ctx context.Context, base, key string, r request) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, r.method, base+r.path, r.body)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: errors.New("build the request")}
	}
	req.Header.Set("xi-api-key", key)
	if r.accept != "" {
		req.Header.Set("Accept", r.accept)
	}
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if r.body != nil {
		req.ContentLength = r.length
	}
	if p.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", p.cfg.UserAgent)
	}
	resp, err := p.keyClient().Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	return resp, nil
}

// keyClient is the client of the calls that carry the key: a redirect away
// from the host the call went to loses the xi-api-key header, which the
// standard client would copy to any host (it strips only Authorization and
// cookies), and stops after five.
func (p *Provider) keyClient() *http.Client {
	client := *p.cfg.HTTP
	check := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Host != via[0].URL.Host {
			next.Header.Del("xi-api-key")
		}
		if check != nil {
			return check(next, via)
		}
		if len(via) >= 5 {
			return errors.New("more than five redirects")
		}
		return nil
	}
	return &client
}

// call sends r and reads the JSON that answers it into out (when not nil). A
// status that is not a 2xx is an *jobs.Error. The status of the answer is
// returned.
func (p *Provider) call(ctx context.Context, base, key string, r request, out any) (int, error) {
	resp, err := p.send(ctx, base, key, r)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, statusError(resp.StatusCode, resp.Header, data, key)
	}
	if err != nil {
		return resp.StatusCode, readError(ctx, err, maxSmall)
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return resp.StatusCode, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the answer of elevenlabs cannot be read")}
	}
	return resp.StatusCode, nil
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
		return &jobs.Error{Class: jobs.Unavailable, Err: fmt.Errorf("reach elevenlabs: %w", err)}
	}
	return fmt.Errorf("call elevenlabs: %w", err)
}

// readError reads a body that broke off. Cut short by the deadline or a stop,
// it is left to the queue, which reads the context.
func readError(ctx context.Context, err error, limit int64) error {
	if ctx.Err() != nil {
		return fmt.Errorf("read the answer of elevenlabs: %w", err)
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		err = fmt.Errorf("the answer is larger than %d MiB", limit>>20)
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the answer of elevenlabs: %w", err)}
}

// fetch brings a file of the person's, from its presigned link or its data
// URL. The link is framy's own storage's, so the key never goes with it, and
// a file larger than the bound, or than the size the queue found for it, is
// refused rather than held.
func (p *Provider) fetch(ctx context.Context, i int, in jobs.Input) ([]byte, error) {
	switch {
	case strings.HasPrefix(in.URL, "data:"):
		meta, enc, found := strings.Cut(in.URL, ",")
		if !found || !strings.HasSuffix(meta, ";base64") {
			return nil, refused("input %d is a data URL that is not base64", i+1)
		}
		if n := base64.StdEncoding.DecodedLen(len(enc)); n > maxInput {
			return nil, refused("input %d is %d MiB, more than framy sends on", i+1, n>>20)
		}
		data, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			return nil, refused("input %d is a data URL that cannot be read", i+1)
		}
		return data, nil
	case strings.HasPrefix(in.URL, "https://"):
	default:
		return nil, refused("input %d is neither an https link nor a data URL", i+1)
	}
	if in.Bytes > maxInput {
		return nil, refused("input %d is %d MiB, more than framy sends on", i+1, in.Bytes>>20)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.URL, nil)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("input %d has no usable link", i+1)}
	}
	if p.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", p.cfg.UserAgent)
	}
	resp, err := p.cfg.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("fetch input %d: %w", i+1, err)
		}
		// The link carries a signature; it is not part of the message.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("fetch input %d: %w", i+1, err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("input %d came back with status %d", i+1, resp.StatusCode)}
	}
	if resp.ContentLength > maxInput {
		return nil, refused("input %d is %d MiB, more than framy sends on", i+1, resp.ContentLength>>20)
	}
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxInput))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("fetch input %d: %w", i+1, err)
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, refused("input %d is larger than %d MiB, which framy sends on", i+1, int64(maxInput)>>20)
		}
		return nil, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("read input %d: %w", i+1, err)}
	}
	if len(data) == 0 {
		return nil, &jobs.Error{Class: jobs.Storage, Err: fmt.Errorf("input %d is empty", i+1)}
	}
	return data, nil
}
