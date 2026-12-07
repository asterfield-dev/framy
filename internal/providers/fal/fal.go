// SPDX-License-Identifier: Apache-2.0

// Package fal runs generations on a person's own fal.ai key, through fal's
// queue at queue.fal.run (docs/design.md, Jobs). Every kind, an image, a
// video and a voice alike, goes through the queue: POST /<endpoint> answers
// at once with a request id, which Submit returns as the job's provider id,
// so the queue saves it before anything else happens and a worker that stops
// mid-run asks about the run instead of paying for another. Poll asks
// GET /<owner>/<app>/requests/<id>/status, and when the run is done reads
// its result from GET /<owner>/<app>/requests/<id>.
//
// A request carries a fal_webhook (callback.go) when framy has a public
// address: fal signs the delivery with its Ed25519 key, and the hook
// (hook.go) only brings the job's next poll forward, so a fast picture is
// not left for the 30 s poll.
//
// A finished file is a link on fal's CDN that needs no key; the queue's Sink
// downloads it through the dialer that refuses private addresses, so this
// adapter returns links and fetches no file itself.
//
// What a run cost is fal's own count of what it billed, the
// x-fal-billable-units header of the result, at the endpoint's price per
// unit: the one fal's pricing API gives the key (GET /v1/models/pricing on
// api.fal.ai), else the one models.go writes down. Without either the run
// keeps its labelled estimate.
package fal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// fal's addresses.
const (
	// DefaultQueueBase is the queue every run goes through.
	DefaultQueueBase = "https://queue.fal.run"
	// DefaultAPIBase is the platform API, where prices are read.
	DefaultAPIBase = "https://api.fal.ai"
	// DefaultJWKSURL holds the public keys fal signs its webhooks with.
	DefaultJWKSURL = "https://rest.fal.ai/.well-known/jwks.json"
)

// DefaultMaxResponse bounds the result of a run: JSON with links to the
// files, never the files themselves.
const DefaultMaxResponse = 8 << 20

// maxSmall bounds an answer that is only JSON about a run: its request id,
// its status, an error, a price.
const maxSmall = 1 << 20

// priceFor is how long a price fal's pricing API gave is kept.
const priceFor = time.Hour

// Queue states of a request.
const (
	statusInQueue    = "IN_QUEUE"
	statusInProgress = "IN_PROGRESS"
	statusCompleted  = "COMPLETED"
)

// Config is how the adapter reaches fal.ai.
type Config struct {
	// QueueBase is the queue, DefaultQueueBase when empty; APIBase the
	// platform API, DefaultAPIBase when empty.
	QueueBase string
	APIBase   string
	// HTTP makes the calls. The queue's context bounds each one, so the
	// client needs no timeout of its own.
	HTTP      *http.Client
	UserAgent string
	// Key returns the person's fal.ai key for the job. An *jobs.Error keeps
	// its class; any other error fails the job as internal. The key never
	// reaches a log or an error.
	Key func(ctx context.Context, j jobs.Job) (string, error)
	// Callbacks puts a fal_webhook on every request. The zero value sends
	// none, and the poll alone finishes the run.
	Callbacks Callbacks
	// MaxResponse bounds the result of a run, DefaultMaxResponse when zero.
	MaxResponse int64
	// Log takes what the adapter notes on its own, such as a price it could
	// not read; it is discarded when nil. No key and no link go in it.
	Log *slog.Logger
}

// Provider is the fal.ai adapter of the job queue.
type Provider struct {
	cfg Config

	mu     sync.Mutex
	prices map[string]price
}

// price is a unit price fal's pricing API gave, and when.
type price struct {
	usd float64
	at  time.Time
}

// New builds the adapter.
func New(cfg Config) *Provider {
	cfg.QueueBase = strings.TrimRight(cfg.QueueBase, "/")
	if cfg.QueueBase == "" {
		cfg.QueueBase = DefaultQueueBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{}
	}
	if cfg.MaxResponse <= 0 {
		cfg.MaxResponse = DefaultMaxResponse
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Provider{cfg: cfg, prices: map[string]price{}}
}

// Submit puts a run in fal's queue and returns its request id. Everything
// framy can check is checked before the key is asked for, so a run refused
// for its settings costs nothing.
func (p *Provider) Submit(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	if j.Kind != catalog.Image && j.Kind != catalog.Video && j.Kind != catalog.Speech {
		return jobs.Submission{}, &jobs.Error{Class: jobs.NoAdapter, Err: fmt.Errorf("framy cannot run a fal.ai %s", j.Kind)}
	}
	c, err := requestFor(j)
	if err != nil {
		return jobs.Submission{}, err
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	link := p.cfg.QueueBase + "/" + c.endpoint
	if p.cfg.Callbacks.Enabled() {
		link += "?" + url.Values{"fal_webhook": {p.cfg.Callbacks.URL(j.ID)}}.Encode()
	}
	resp, err := p.send(ctx, key, http.MethodPost, link, c.body)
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
	var ans struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
	}
	// The request went out and fal took it: a run whose id cannot be read
	// is not sent again, since it may be paid.
	if json.Unmarshal(data, &ans) != nil || !requestIDPattern.MatchString(ans.RequestID) {
		return jobs.Submission{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("fal.ai took the request and its answer has no request id; the run may have been paid")}
	}
	return jobs.Submission{ProviderJobID: runID(c.endpoint, ans.RequestID)}, nil
}

// Poll asks about a run Submit put in the queue, and reads its result once
// it is done. Asking costs nothing.
func (p *Provider) Poll(ctx context.Context, j jobs.Job) (jobs.Outcome, error) {
	endpoint, requestID, err := parseRunID(j.ProviderJobID)
	if err != nil {
		return jobs.Outcome{}, err
	}
	// An offer gone from the table since the run went out still has a
	// result: the job's kind says which files to take.
	spec := specs[j.Offer.ProviderModelID]
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Outcome{}, err
	}
	base := p.cfg.QueueBase + "/" + baseApp(endpoint) + "/requests/" + requestID
	resp, err := p.send(ctx, key, http.MethodGet, base+"/status?logs=0", nil)
	if err != nil {
		return jobs.Outcome{}, err
	}
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	resp.Body.Close()
	switch {
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted:
		return jobs.Outcome{}, askError(statusError(resp.StatusCode, resp.Header, data, key))
	case err != nil:
		return jobs.Outcome{}, readError(ctx, err, maxSmall)
	}
	var st struct {
		Status    string          `json:"status"`
		Error     string          `json:"error"`
		ErrorType string          `json:"error_type"`
		Detail    json.RawMessage `json:"detail"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the run's status cannot be read")}
	}
	switch strings.ToUpper(st.Status) {
	case statusInQueue, statusInProgress:
		return jobs.Outcome{Running: true}, nil
	case statusCompleted:
	default:
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("fal.ai says the run is %q", clipWords(st.Status))}
	}
	if st.Error != "" || st.ErrorType != "" {
		// The runner failed the run; the result answers with the same.
		return jobs.Outcome{Err: runError(st.ErrorType, st.Error, key)}, nil
	}
	return p.result(ctx, key, base, endpoint, spec, j.Kind)
}

// result reads a finished run's result and what it cost.
func (p *Provider) result(ctx context.Context, key, link, endpoint string, spec offerSpec, kind catalog.Kind) (jobs.Outcome, error) {
	resp, err := p.send(ctx, key, http.MethodGet, link, nil)
	if err != nil {
		return jobs.Outcome{Ready: true}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, p.cfg.MaxResponse))
	if resp.StatusCode != http.StatusOK {
		pe := statusError(resp.StatusCode, resp.Header, data, key)
		if failedRun(resp.StatusCode) {
			// The runner refused or failed the run: the result is its
			// verdict, and asking again changes nothing.
			return jobs.Outcome{Err: pe}, nil
		}
		return jobs.Outcome{Ready: true}, askError(pe)
	}
	if err != nil {
		return jobs.Outcome{Ready: true}, readError(ctx, err, p.cfg.MaxResponse)
	}
	cost := p.cost(ctx, key, endpoint, spec, resp.Header)
	out := outcomeOf(data, spec, kind)
	out.CostUSD = cost
	return out, nil
}

// failedRun: an answer of the result that is the run's own verdict, a 4xx
// other than the key, money or a wait. A 5xx may be the queue's and not the
// run's, so it is asked again until the hour is up.
func failedRun(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound,
		http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status >= 400 && status < 500
}

// askError turns a refusal of a question about a run into trouble asking:
// the run went out and is likely paid, so a refusal of the question is
// never the run's ending. A key or money error keeps its class, which the
// queue reads as trouble with the asking.
func askError(pe *jobs.Error) error {
	switch pe.Class {
	case jobs.Refused, jobs.Moderation, jobs.Invalid:
		return fmt.Errorf("ask about the run: %w", pe.Err)
	}
	return pe
}

// Cancel asks fal to drop a run still in its queue. A run that started may
// still finish, and be paid. ErrFinished: the run had finished already.
func (p *Provider) Cancel(ctx context.Context, j jobs.Job) error {
	endpoint, requestID, err := parseRunID(j.ProviderJobID)
	if err != nil {
		return err
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return err
	}
	link := p.cfg.QueueBase + "/" + baseApp(endpoint) + "/requests/" + requestID + "/cancel"
	resp, err := p.send(ctx, key, http.MethodPut, link, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		return nil
	case resp.StatusCode == http.StatusBadRequest && bytes.Contains(data, []byte("ALREADY_COMPLETED")):
		return ErrFinished
	}
	return statusError(resp.StatusCode, resp.Header, data, key)
}

// ErrFinished: a run fal could not cancel, since it had finished.
var ErrFinished = errors.New("the run finished before it could be cancelled")

func (p *Provider) key(ctx context.Context, j jobs.Job) (string, error) {
	if p.cfg.Key == nil {
		return "", &jobs.Error{Class: jobs.Key, Err: errors.New("no fal.ai key is configured")}
	}
	key, err := p.cfg.Key(ctx, j)
	var pe *jobs.Error
	switch {
	case errors.As(err, &pe):
		return "", pe
	case err != nil:
		return "", &jobs.Error{Class: jobs.Internal, Err: fmt.Errorf("find the key: %w", err)}
	case key == "":
		return "", &jobs.Error{Class: jobs.Key, Err: errors.New("no fal.ai key pays for this job")}
	}
	return key, nil
}

// send makes a call with the key. The key goes in a header, never in the
// URL, which logs keep. The caller reads and closes the answer.
func (p *Provider) send(ctx context.Context, key, method, link string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, &jobs.Error{Class: jobs.Internal, Err: err}
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, link, rd)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	req.Header.Set("Authorization", "Key "+key)
	req.Header.Set("Accept", "application/json")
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
// and a deadline or a stop is left to the queue. The URL is dropped: the
// webhook's carries its capability.
func transportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	var dns *net.DNSError
	if errors.As(err, &op) && op.Op == "dial" || errors.As(err, &dns) {
		return &jobs.Error{Class: jobs.Unavailable, Err: fmt.Errorf("reach fal.ai: %w", err)}
	}
	return fmt.Errorf("call fal.ai: %w", err)
}

// readError reads a body that broke off. Cut short by the deadline or a
// stop, it is left to the queue, which reads the context.
func readError(ctx context.Context, err error, limit int64) error {
	if ctx.Err() != nil {
		return fmt.Errorf("read the answer of fal.ai: %w", err)
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		err = fmt.Errorf("the answer is larger than %d MiB", limit>>20)
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the answer of fal.ai: %w", err)}
}

// The parts of a run's id. A segment of an endpoint starts with a letter or
// a digit, so "." and ".." never reach a path; a request id is fal's UUID,
// or anything as plain.
var (
	segmentPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

// validEndpoint: an endpoint id of two segments or more, <owner>/<app>
// and its subpath, each one safe in a path.
func validEndpoint(endpoint string) bool {
	parts := strings.Split(endpoint, "/")
	if len(parts) < 2 || len(parts) > 8 {
		return false
	}
	for _, s := range parts {
		if !segmentPattern.MatchString(s) {
			return false
		}
	}
	return true
}

// baseApp is the <owner>/<app> of an endpoint: fal's queue answers about a
// request under the app, without the subpath it was sent to
// (alibaba/happy-wan/text-to-video asks under alibaba/happy-wan).
func baseApp(endpoint string) string {
	parts := strings.SplitN(endpoint, "/", 3)
	return parts[0] + "/" + parts[1]
}

// runID is the job's provider id: the endpoint the run went to and fal's
// request id. The endpoint gives the app to ask under and the price of
// a unit, which a poll cannot work out again: it does not have the inputs
// that chose it.
func runID(endpoint, requestID string) string { return endpoint + "|" + requestID }

func parseRunID(id string) (endpoint, requestID string, err error) {
	endpoint, requestID, ok := strings.Cut(id, "|")
	if !ok || !validEndpoint(endpoint) || !requestIDPattern.MatchString(requestID) {
		return "", "", &jobs.Error{Class: jobs.Internal, Err: errors.New("the job has no usable fal.ai request id")}
	}
	return endpoint, requestID, nil
}

// cost is what a finished run cost: fal's billable units at the endpoint's
// price per unit. Nil when fal gave no units or framy has no price, and the
// run keeps its estimate.
func (p *Provider) cost(ctx context.Context, key, endpoint string, spec offerSpec, h http.Header) *float64 {
	raw := strings.TrimSpace(h.Get("X-Fal-Billable-Units"))
	if raw == "" {
		return nil
	}
	units, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(units) || units < 0 || units > 1e9 {
		p.cfg.Log.Warn("fal.ai billable units cannot be read", "endpoint", endpoint)
		return nil
	}
	unit, ok := p.unitPrice(ctx, key, endpoint)
	if !ok {
		unit, ok = spec.unitPrice(endpoint)
	}
	if !ok || unit <= 0 {
		p.cfg.Log.Warn("fal.ai run has no price per unit; it keeps its estimate", "endpoint", endpoint)
		return nil
	}
	usd := units * unit
	return &usd
}

// unitPrice asks fal's pricing API what the key pays for a unit of the
// endpoint, in USD. A price is kept an hour, apart for each key, since an
// account may have prices of its own. Asking costs nothing; a failure says
// nothing and the caller falls back.
func (p *Provider) unitPrice(ctx context.Context, key, endpoint string) (float64, bool) {
	sum := sha256.Sum256([]byte(key))
	slot := hex.EncodeToString(sum[:8]) + " " + endpoint
	p.mu.Lock()
	pr, ok := p.prices[slot]
	p.mu.Unlock()
	if ok && time.Since(pr.at) < priceFor {
		return pr.usd, true
	}
	link := p.cfg.APIBase + "/v1/models/pricing?" + url.Values{"endpoint_id": {endpoint}}.Encode()
	resp, err := p.send(ctx, key, http.MethodGet, link, nil)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxSmall))
	if err != nil || resp.StatusCode != http.StatusOK {
		p.cfg.Log.Info("fal.ai price not read", "endpoint", endpoint, "status", resp.StatusCode)
		return 0, false
	}
	// As of 7 December 2026 fal answers
	// {"prices":[{"endpoint_id":"…","unit_price":0.025,"unit":"seconds","currency":"USD"}],
	// "next_cursor":null,"has_more":false}.
	var ans struct {
		Prices []struct {
			EndpointID string  `json:"endpoint_id"`
			UnitPrice  float64 `json:"unit_price"`
			Currency   string  `json:"currency"`
		} `json:"prices"`
	}
	if json.Unmarshal(data, &ans) != nil {
		return 0, false
	}
	for _, x := range ans.Prices {
		if x.EndpointID == endpoint && strings.EqualFold(x.Currency, "USD") && x.UnitPrice > 0 {
			p.mu.Lock()
			p.prices[slot] = price{usd: x.UnitPrice, at: time.Now()}
			p.mu.Unlock()
			return x.UnitPrice, true
		}
	}
	return 0, false
}
