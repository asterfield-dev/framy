// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// Jobs is the site's job path, which the agent API prices, checks and
// makes its runs through, so a run in the vocabulary is the job the
// composer would make of the same choices: *api.API.
type Jobs interface {
	// QuoteRuns prices and checks runs as POST /api/quote does.
	QuoteRuns(r *http.Request, user int64, specs []api.RunSpec) ([]api.Quoted, error)
	// Files are the person's files among ids, in their order.
	Files(ctx context.Context, user int64, ids []int64) ([]api.InputAsset, error)
	// Runs are the person's runs that ids find, by id, in one read
	// (api.GroupRuns): a run of the agent API whole, any other job alone.
	Runs(ctx context.Context, user int64, ids []int64) (map[int64]api.Run, error)
	// KeptVoice is the provider of a voice the person keeps (custom_voice),
	// or its refusal.
	KeptVoice(ctx context.Context, user, id int64) (string, *api.Refusal, error)
	// ContinuationOf is a job as a run that goes on from it sees it.
	ContinuationOf(ctx context.Context, user, id int64) (api.Continuation, error)
	// PrepareRun checks and prices the jobs of a run as POST /api/jobs does
	// one, and StartRun queues them as one batch of surface cli, all or
	// none; ByKey finds the first job a run's key started.
	PrepareRun(r *http.Request, user int64, specs []api.RunSpec) ([]api.Prepared, *api.Refusal, error)
	StartRun(ctx context.Context, user int64, key, digest string, jobs []api.Prepared, deliver bool) ([]int64, bool, error)
	ByKey(ctx context.Context, key string) (int64, bool, error)
	// Links are presigned links to the person's files.
	Links(ctx context.Context, user int64, ids []int64) (map[int64]string, error)
	// OpenStream follows jobs on one of the person's event streams, which
	// the site's tabs count too.
	OpenStream(user int64, jobIDs []int64) (*api.Stream, *api.Refusal)
	// History is a page of the person's queued jobs, newest first.
	History(ctx context.Context, user, before int64, limit int) ([]api.State, error)
	// Cancel cancels a queued job: jobs.ErrRunning once it started.
	Cancel(ctx context.Context, id int64) error
	// AccountOf is the person's name, keys, spending and files.
	AccountOf(r *http.Request, user int64) (api.Account, error)
}

// Codes the agent API answers beside the contract's own, as the site's API
// answers them.
const (
	codeSignIn       = "sign_in"
	codeUnavailable  = "unavailable"
	codeBadRequest   = "bad_request"
	codeTooLarge     = "too_large"
	codeNotFound     = "not_found"
	codeCannotCont   = "cannot_continue"
	codeJobRunning   = "job_running"
	codePriceChanged = "price_changed"
)

// The limits of a run's request, as the site's.
const (
	maxInputs = 16
)

// refusal is an answer that is not a success.
type refusal struct {
	status     int
	body       agentapi.Error
	retryAfter time.Duration
}

func newRefusal(status int, code, message string) *refusal {
	return &refusal{status: status, body: agentapi.Error{Code: code, Message: message}}
}

func badRequest(field, message string) *refusal {
	e := newRefusal(http.StatusBadRequest, codeBadRequest, message)
	e.body.Field = field
	return e
}

// freeGone refuses pay free: framy had a free allowance until 10 December
// 2026 and pays for no run since. Exit 4, as every refusal of who pays.
func freeGone() *refusal {
	e := newRefusal(http.StatusUnprocessableEntity, agentapi.ErrFreeGone,
		"framy has no free allowance any more: every run goes on your own key; pay with auto or a provider")
	e.body.Field = "pay"
	return e
}

func badValue(field, message string, allowed ...any) *refusal {
	e := newRefusal(http.StatusUnprocessableEntity, agentapi.ErrBadValue, message)
	e.body.Field, e.body.Allowed = field, allowed
	return e
}

// fromSite is the site's refusal in the agent API's words: the same body,
// read as agentapi.Error, so its every key reaches the agent.
func fromSite(e *api.Refusal) *refusal {
	out := &refusal{status: e.Status(), retryAfter: e.RetryAfter()}
	if err := json.Unmarshal(e.JSON(), &out.body); err != nil {
		out.body = agentapi.Error{Code: e.Code()}
	}
	return out
}

// fromField is a refusal of the mapping of fields (catalog.FieldError).
func fromField(e *catalog.FieldError) *refusal {
	out := newRefusal(http.StatusUnprocessableEntity, e.Code, e.Message)
	out.body.Field, out.body.Allowed, out.body.Min, out.body.Max = e.Field, e.Allowed, e.Min, e.Max
	return out
}

func (e *refusal) write(w http.ResponseWriter) {
	if e.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int((e.retryAfter+time.Second-1)/time.Second))))
	}
	writeJSON(w, e.status, e.body)
}

// require is the signed-in person of a route that needs one, or false
// after answering 401, or 503 when the sessions could not be read.
func (a *API) require(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if a.cfg.Person == nil {
		newRefusal(http.StatusUnauthorized, codeSignIn, "sign in first: framy login").write(w)
		return 0, false
	}
	id, ok, err := a.cfg.Person(r)
	switch {
	case err != nil:
		a.log.Error("look up the person of a request", "path", r.URL.Path, "error", err)
		e := newRefusal(http.StatusServiceUnavailable, codeUnavailable, "framy cannot tell who is signed in just now; try again")
		e.retryAfter = 5 * time.Second
		e.write(w)
		return 0, false
	case !ok || id == 0:
		newRefusal(http.StatusUnauthorized, codeSignIn, "sign in first: framy login").write(w)
		return 0, false
	}
	return id, true
}

// readJSON reads the body, one JSON object of known fields, into v. A
// field the server does not know is refused rather than dropped: it could
// be one that changes what is paid.
func readJSON(r *http.Request, v any) *refusal {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return newRefusal(http.StatusRequestEntityTooLarge, codeTooLarge, "the request is too big")
		}
		msg := "the body must be a JSON object"
		var typ *json.UnmarshalTypeError
		switch {
		case errors.As(err, &typ):
			msg += ": field " + typ.Field + " has the wrong type"
		case strings.HasPrefix(err.Error(), "json: unknown field"):
			msg += ": " + strings.TrimPrefix(err.Error(), "json: ") + "; framy update may know it"
		}
		return badRequest("", msg)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badRequest("", "the body must be one JSON object")
	}
	return nil
}

// runInput is one file of a run, with its medium: image, video or audio.
type runInput struct {
	in    agentapi.Input
	media string
	// asset is the person's file; nil for a file a quote names by Meta.
	asset *api.InputAsset
	// at is the input's place in the request, for its name, inputs[at].
	at int
}

// unmeasured reports a clip named by Meta without its seconds: the CLI
// cannot read the length of every file (WebM, MP3), and framy measures it
// once the file is uploaded.
func (i runInput) unmeasured() bool {
	return i.asset == nil && (i.media == "video" || i.media == "audio") && i.in.Meta.Seconds <= 0
}

func mediaOf(contentType string) string {
	kind, _, _ := strings.Cut(contentType, "/")
	switch kind {
	case "image", "video", "audio":
		return kind
	}
	return ""
}

// asked is a RunRequest read and checked against what holds for every
// model: the model it names, the fields typed, the files with their media
// in the order sent, and the video it goes on from.
type asked struct {
	req   agentapi.RunRequest
	raw   *view
	vw    *view
	count int
	// fields are the request's, count and fast included, for the mapping
	// to check against each offer.
	fields map[string]any
	inputs []runInput
	pay    string
	cont   *continuedJob
	// voiceAt is the provider of the kept voice the run speaks with
	// (custom_voice), "" for none.
	voiceAt string
}

// continuedJob is the job a run goes on from, and what it made.
type continuedJob struct {
	job int64
	c   api.Continuation
}

// sources the agent may name, besides auto.
var sources = []string{agentapi.PayOpenRouter, agentapi.PayOpenAI, agentapi.PayGemini, agentapi.PayXAI, agentapi.PayAlibaba, agentapi.PayElevenLabs, agentapi.PayFal}

// readRun checks a RunRequest and reads the files and the run it names. A
// quote may name files by Meta; a run takes only the person's files.
func (a *API) readRun(r *http.Request, user int64, c *catalogView, p payer, req agentapi.RunRequest, quote bool) (*asked, *refusal, error) {
	ctx := r.Context()
	x := &asked{req: req, count: 1, pay: req.Pay}
	if x.pay == "" {
		x.pay = agentapi.PayAuto
	}
	if x.pay == agentapi.PayFreeGone {
		return nil, freeGone(), nil
	}
	if x.pay != agentapi.PayAuto && !slices.Contains(sources, x.pay) {
		return nil, badValue("pay", "pay is auto, openrouter, openai, gemini, xai, alibaba, elevenlabs or fal", agentapi.PayAuto,
			agentapi.PayOpenRouter, agentapi.PayOpenAI, agentapi.PayGemini, agentapi.PayXAI, agentapi.PayAlibaba, agentapi.PayElevenLabs, agentapi.PayFal), nil
	}
	if req.Kind != "" && req.Kind != agentapi.KindImage && req.Kind != agentapi.KindVideo && req.Kind != agentapi.KindSpeech {
		return nil, badValue("kind", "kind is image, video or speech", agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech), nil
	}
	if len(req.Inputs) > maxInputs {
		return nil, badRequest("inputs", fmt.Sprintf("at most %d input files", maxInputs)), nil
	}
	if cont := req.Continue; cont != nil {
		if cont.Run <= 0 || cont.Result < 0 {
			return nil, badRequest("continue", "continue names a run of yours and, for a run of several, its result"), nil
		}
		job, bad, err := a.continuedJob(ctx, user, *cont)
		if err != nil || bad != nil {
			return nil, bad, err
		}
		cj, err := a.cfg.Jobs.ContinuationOf(ctx, user, job)
		if errors.Is(err, api.ErrNotFound) {
			return nil, runNotFound(), nil
		}
		if err != nil {
			return nil, nil, err
		}
		x.cont = &continuedJob{job: job, c: cj}
		if req.Model == "" {
			req.Model = cj.ModelID
		}
	}

	if bad := a.onModel(c, p, x, req.Model, req.Kind); bad != nil {
		return nil, bad, nil
	}
	if req.CustomVoice != 0 {
		if x.vw.m.Kind != catalog.Speech {
			return nil, badValue("custom_voice", "only a voice model speaks with a voice of yours"), nil
		}
		provider, refused, err := a.cfg.Jobs.KeptVoice(ctx, user, req.CustomVoice)
		if err != nil {
			return nil, nil, err
		}
		if refused != nil {
			return nil, fromSite(refused), nil
		}
		x.voiceAt = provider
	}

	// The files, by role.
	var ids []int64
	for i, in := range req.Inputs {
		field := fmt.Sprintf("inputs[%d]", i)
		switch {
		case !slices.Contains([]string{agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource}, in.Role):
			return nil, badValue(field+".role", "a role is ref, start, end or source",
				agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource), nil
		case in.File < 0, in.File == 0 && in.Meta == nil:
			return nil, badRequest(field+".file", "file is the id of a file of yours"), nil
		case in.File == 0 && !quote:
			return nil, badRequest(field+".file", "a run takes uploaded files: upload it first, then name its id"), nil
		case in.File != 0 && in.Meta != nil:
			return nil, badRequest(field, "name a file by its id or by meta, not both"), nil
		}
		if in.Meta != nil {
			if msg := api.FileMeta(*in.Meta).Problem(); msg != "" {
				return nil, badRequest(field+".meta", msg), nil
			}
			continue
		}
		ids = append(ids, in.File)
	}
	var found map[int64]api.InputAsset
	if len(ids) > 0 {
		assets, err := a.cfg.Jobs.Files(ctx, user, ids)
		if err != nil {
			return nil, nil, err
		}
		found = make(map[int64]api.InputAsset, len(assets))
		for _, as := range assets {
			found[as.ID] = as
		}
	}
	for i, in := range req.Inputs {
		ri := runInput{in: in, at: i}
		if in.Meta != nil {
			ri.media = mediaOf(in.Meta.ContentType)
		} else {
			as, ok := found[in.File]
			if !ok {
				// Another person's file is answered as one that does not
				// exist, word for word.
				e := newRefusal(http.StatusNotFound, codeNotFound, "no file of yours has this id")
				e.body.Field = fmt.Sprintf("inputs[%d].file", i)
				return nil, e, nil
			}
			ri.asset, ri.media = &as, mediaOf(as.ContentType)
		}
		if ri.media == "" {
			return nil, badValue(fmt.Sprintf("inputs[%d]", i), "an input is a picture, a clip or a sound"), nil
		}
		// Which medium goes in which role, and the order the job takes
		// them, are the catalog's (catalog.Vocabulary.Resolve).
		x.inputs = append(x.inputs, ri)
		if x.voiceAt != "" && ri.media == "audio" && ri.in.Role != agentapi.RoleSource {
			return nil, badValue("custom_voice", "a run speaks with a voice you keep or clones one from a recording, not both"), nil
		}
	}
	return x, nil, nil
}

// onModel reads the run on the model it names, the request's own or one a
// quote compares it on: the model, the kind it makes, the fields typed and
// the count.
func (a *API) onModel(c *catalogView, p payer, x *asked, model, kind string) *refusal {
	if model == "" {
		return badRequest("model", "model is needed: an id or a short id from framy models")
	}
	raw := c.lookup(model)
	if raw == nil {
		return newRefusal(http.StatusNotFound, agentapi.ErrUnknownModel,
			"no model has the id or short id "+model+"; framy models lists them")
	}
	x.raw = raw
	if x.vw = raw.forPayer(p); x.vw == nil {
		return p.needsPlan()
	}
	if kind != "" && kind != string(x.vw.m.Kind) {
		return badValue("kind", fmt.Sprintf("%s makes %ss", x.vw.m.ID, x.vw.m.Kind), string(x.vw.m.Kind))
	}
	x.req.Kind, x.req.Model = string(x.vw.m.Kind), x.vw.m.ID
	// A model that reads no text (Voice Changer, Voice Isolator, Dubbing,
	// Creatify Aurora) says so, and does not drop the prompt unseen.
	if !takesText(x.vw.m) && strings.TrimSpace(x.req.Prompt) != "" {
		return badValue("prompt", x.vw.m.ID+" takes no text; leave the prompt out")
	}
	if x.vw.m.Kind == catalog.Speech {
		if bad := textRefusal(x.vw.m, x.req.Prompt, x.req.Fields); bad != nil {
			return bad
		}
		if x.req.Deliver {
			return badValue("deliver", "framy does not send a voice to Telegram: the run's files are downloaded, and the site has them")
		}
	}

	x.fields, x.count = map[string]any{}, 1
	for name, v := range x.req.Fields {
		if v == nil {
			continue
		}
		if bad := a.typed(x.vw, name, v); bad != nil {
			return bad
		}
		x.fields[name] = v
	}
	if v, ok := x.fields[agentapi.FieldCount]; ok {
		n, _ := v.(float64)
		most := agentapi.MaxCountImages
		if x.vw.m.Kind == catalog.Video {
			most = agentapi.MaxCountVideos
		}
		if n != math.Trunc(n) || n < 1 || n > float64(most) {
			e := badValue(agentapi.FieldCount, fmt.Sprintf("count is a whole number from 1 to %d", most))
			e.body.Min, e.body.Max = ptr(1), ptr(float64(most))
			return e
		}
		x.count = int(n)
	}
	return nil
}

// typed refuses a value of the wrong JSON type for its field: a number
// for an integer or a range, and for a duration, whose one word is auto; a
// string for an enum or a text; true or false for a boolean. A field the
// vocabulary does not know, or that no offer of the model has, is left to
// the mapping, which names it (unsupported_field). The values or the range
// a refusal names are those of every offer of the model together.
func (a *API) typed(vw *view, name string, v any) *refusal {
	vf, ok := a.cfg.Vocabulary.Field(name)
	if !ok {
		return nil
	}
	var fs []catalog.OfferField
	for _, o := range vw.offers {
		if f, ok := o.om.Field(name); ok {
			fs = append(fs, f)
		}
	}
	if len(fs) == 0 {
		return nil
	}
	_, isNumber := v.(float64)
	_, isString := v.(string)
	_, isBool := v.(bool)
	var fits bool
	var says string
	switch {
	case vf.Type == catalog.Enum && vf.Unit == "seconds":
		fits, says = isNumber || v == "auto", "a number of seconds, or auto"
	case vf.Type == catalog.Enum || vf.Type == catalog.Text:
		fits, says = isString, "a string"
	case vf.Type == catalog.Boolean:
		fits, says = isBool, "true or false"
	default:
		fits, says = isNumber, "a number"
	}
	if fits {
		return nil
	}
	e := badValue(name, fmt.Sprintf("%s is %s, not %s", name, says, string(jsonOf(v))))
	for _, f := range fs {
		if f.Type == catalog.Boolean || vf.Type == catalog.Boolean {
			e.body.Allowed, e.body.Min, e.body.Max = []any{false, true}, nil, nil
			break
		}
		for _, x := range f.Values {
			if !slices.ContainsFunc(e.body.Allowed, func(y any) bool { return sameJSON(x, y) }) {
				e.body.Allowed = append(e.body.Allowed, x)
			}
		}
		if f.Min != nil && (e.body.Min == nil || *f.Min < *e.body.Min) {
			e.body.Min = ptr(*f.Min)
		}
		if f.Max != nil && (e.body.Max == nil || *f.Max > *e.body.Max) {
			e.body.Max = ptr(*f.Max)
		}
	}
	if name == agentapi.FieldCount {
		most := agentapi.MaxCountImages
		if vw.m.Kind == catalog.Video {
			most = agentapi.MaxCountVideos
		}
		e.body.Allowed, e.body.Min, e.body.Max = nil, ptr(1), ptr(float64(most))
	}
	return e
}

func ptr(f float64) *float64 { return &f }

// runNotFound answers a run that is not the person's, another person's
// included, word for word as one that does not exist.
func runNotFound() *refusal {
	e := newRefusal(http.StatusNotFound, codeNotFound, "no run of yours has this id")
	e.body.Field = "continue"
	return e
}

func cannotContinue(run int64, msg string) *refusal {
	e := newRefusal(http.StatusUnprocessableEntity, codeCannotCont, msg)
	e.body.Extra = map[string]json.RawMessage{"continue": json.RawMessage(strconv.FormatInt(run, 10))}
	return e
}

// runJobs is the run job id is part of (api.GroupRuns): the jobs of one
// POST runs share a batch and are surface cli, and only such a batch is one
// run; any other job, a site press of several models included, is a run of
// its own (docs/agents.md, Runs). The run's id is its first job's, deleted
// or not, and any of its jobs' ids finds it, a deleted one's too while the
// run keeps a job. api.ErrNotFound for a job that is not the person's.
func runJobs(ctx context.Context, j Jobs, user, id int64) (api.Run, error) {
	runs, err := j.Runs(ctx, user, []int64{id})
	if err != nil {
		return api.Run{}, err
	}
	run, ok := runs[id]
	if !ok {
		return api.Run{}, api.ErrNotFound
	}
	return run, nil
}

// numbered is a result of a run with its number.
type numbered struct {
	job   int64
	n     int
	first bool
	f     api.Result
}

// numbers are the results of a run, each with its number: a run of the
// agent API numbers each by the frame it was queued for (BatchFrames), so
// a number never moves while the run goes and jobs end out of order, and a
// job that made fewer results than it asked leaves a gap; any other run is
// one job, which numbers its results in order. first marks the first
// result of its job.
func numbers(run api.Run) []numbered {
	var out []numbered
	extra := 0
	for _, st := range run.Jobs {
		for _, fr := range st.BatchFrames {
			extra = max(extra, int(fr)+1)
		}
	}
	for _, st := range run.Jobs {
		byFrame := st.Surface == string(jobs.CLI) && st.Batch != ""
		for i, f := range st.Results {
			n := i + 1
			switch {
			case byFrame && i < len(st.BatchFrames):
				n = int(st.BatchFrames[i]) + 1
			case byFrame:
				// More results than the job asked: after every frame.
				extra++
				n = extra
			}
			out = append(out, numbered{job: st.ID, n: n, first: i == 0, f: f})
		}
	}
	return out
}

// continuedJob is the job of a run whose video a run goes on from: its
// only video, or the result numbered n, as the run numbers them (numbers).
func (a *API) continuedJob(ctx context.Context, user int64, c agentapi.Continue) (int64, *refusal, error) {
	run, err := runJobs(ctx, a.cfg.Jobs, user, c.Run)
	if errors.Is(err, api.ErrNotFound) {
		return 0, runNotFound(), nil
	}
	if err != nil {
		return 0, nil, err
	}
	if c.Result == 0 && len(run.Jobs) == 1 {
		// The site's check says why a job that is not done, or made no
		// video, cannot go on.
		return run.Jobs[0].ID, nil, nil
	}
	var videos []numbered
	for _, r := range numbers(run) {
		if strings.HasPrefix(r.f.ContentType, "video/") && (c.Result == 0 || c.Result == r.n) {
			videos = append(videos, r)
		}
	}
	switch {
	case c.Result == 0 && len(videos) != 1:
		return 0, cannotContinue(c.Run, fmt.Sprintf("run %d has %d videos; name one as %d-<n>", c.Run, len(videos), c.Run)), nil
	case len(videos) == 0:
		return 0, cannotContinue(c.Run, fmt.Sprintf("run %d has no video %d", c.Run, c.Result)), nil
	case !videos[0].first:
		return 0, cannotContinue(c.Run, fmt.Sprintf("result %d of run %d is not the first video of its job, and only that one goes on", c.Result, c.Run)), nil
	}
	return videos[0].job, nil, nil
}
