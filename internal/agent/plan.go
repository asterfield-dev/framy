// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/price"
)

// candidate is one way to pay a run: a source and the offer it runs on,
// resolved by the catalog (catalog.Vocabulary.Resolve), then priced and
// checked by the site's quote, job by job.
type candidate struct {
	source string
	// m and of are the model and offer the run goes to: the fast model's
	// for fast, once resolved.
	m  catalog.Model
	of catalog.Offer
	// conn is the person's key at the source; nil for free and for a
	// source they have not connected.
	conn *keys.Connection
	free bool
	plan free.Plan
	// rs is the run on the offer, every field resolved; settings are its
	// settings less the continuation's, which the site's job path fills
	// from the job continued.
	rs       catalog.Resolved
	settings map[string]any
	// sizes are the results each job makes, in order.
	sizes []int
	// single is the quote of one result; jobs the quote of each job.
	single api.Quoted
	jobs   []api.Quoted
	est    price.Estimate
	// refusal is why the run would not go this way; nil when it would.
	refusal *refusal
}

// fits reports whether the offer takes the run as asked, every field and
// input: a refusal it has is about paying alone.
func (cd *candidate) fits() bool {
	return cd.refusal == nil || agentapi.ExitCode(cd.refusal.body.Code) == agentapi.ExitMoney
}

// healthy reports whether the key has no problem a run would meet.
func (cd *candidate) healthy() bool {
	return cd.conn == nil || cd.conn.Status == keys.Valid || cd.conn.Status == keys.Verified
}

// connected reports whether the person can pay through the candidate's
// source: free for anyone signed in, a key that the provider did not
// refuse.
func (cd *candidate) connected() bool {
	return cd.free || (cd.conn != nil && cd.conn.Status != keys.Invalid)
}

// planned is a run resolved: the payer chosen and why, or why none can
// pay, which a quote still describes.
type planned struct {
	x   *asked
	cd  *candidate
	why string
	// refusal is why the run would be refused now: a refusal about paying,
	// which the plan carries; cd is the way it would have gone.
	refusal *refusal
	usage   *free.Usage
}

// resolve turns a run in the vocabulary into the composer's run, as POST
// runs would start it now: the payer, the offer, the settings, the jobs
// and their price. A refusal that is not about paying comes back alone;
// one about paying comes with the plan it refuses.
func (a *API) resolve(r *http.Request, user int64, c *catalogView, p payer, req agentapi.RunRequest, quote bool) (*planned, *refusal, error) {
	x, bad, err := a.readRun(r, user, c, req, quote)
	if err != nil || bad != nil {
		return nil, bad, err
	}
	cands, bad := a.candidates(c, p, x)
	if bad != nil {
		return nil, bad, nil
	}
	if err := a.price(r, user, c, x, p, cands); err != nil {
		return nil, nil, err
	}
	return a.choose(c, x, p, cands)
}

// candidates are the ways the run may be paid, as the source asked allows:
// for auto the free allowance and each offer of the model, connected or
// not; for a source named, its offer alone; for a continuation, the
// provider that made the video.
func (a *API) candidates(c *catalogView, p payer, x *asked) ([]*candidate, *refusal) {
	m := x.vw.m
	var out []*candidate
	add := func(source string, of catalog.Offer, isFree bool) {
		cd := &candidate{source: source, m: m, of: of, free: isFree}
		if !isFree {
			if conn, ok := p.conns[of.Provider]; ok {
				cd.conn = &conn
			}
		}
		out = append(out, cd)
	}
	offers := x.vw.offers
	sourcesOf := func() []any {
		var s []any
		if x.vw.plan != nil && x.cont == nil {
			s = append(s, agentapi.PayFree)
		}
		for _, o := range offers {
			s = append(s, o.source)
		}
		return s
	}
	switch {
	case x.cont != nil:
		provider := x.cont.c.Provider
		if x.vw.m.ID != x.cont.c.ModelID {
			return nil, badValue("model", fmt.Sprintf("run %d goes on with %s, which made its video", x.req.Continue.Run, x.cont.c.ModelID), x.cont.c.ModelID)
		}
		if x.pay != agentapi.PayAuto && x.pay != provider {
			return nil, badValue("pay", fmt.Sprintf("a run that goes on from a video is paid by %s, which made it, on your key", catalog.ProviderName(provider)), provider)
		}
		i := slices.IndexFunc(offers, func(o offerView) bool { return o.source == provider })
		if i < 0 {
			return nil, cannotContinue(x.req.Continue.Run, fmt.Sprintf("%s no longer runs %s", catalog.ProviderName(provider), m.ID))
		}
		add(provider, offers[i].of, false)
	case x.pay == agentapi.PayFree:
		of := offers[0].of
		for _, o := range offers {
			if _, ok := free.PlanOf(o.of.ID); ok {
				of = o.of
				break
			}
		}
		// An offer of no plan is refused by the site's quote, as POST
		// /api/jobs refuses it: not_free.
		add(agentapi.PayFree, of, true)
	case x.pay != agentapi.PayAuto:
		i := slices.IndexFunc(offers, func(o offerView) bool { return o.source == x.pay })
		if i < 0 {
			return nil, badValue("pay", fmt.Sprintf("%s is not offered by %s; pay with %s", m.ID, catalog.ProviderName(x.pay), orWords(sourcesOf())), sourcesOf()...)
		}
		add(x.pay, offers[i].of, false)
	default:
		if x.vw.plan != nil {
			for _, o := range offers {
				if o.of.ID == x.vw.plan.Offer {
					add(agentapi.PayFree, o.of, true)
				}
			}
		}
		for _, o := range offers {
			add(o.source, o.of, false)
		}
	}
	for _, cd := range out {
		if cd.free {
			cd.plan, _ = free.PlanOf(cd.of.ID)
		}
	}
	return out, nil
}

// price resolves the run on each candidate's offer in the composer's
// order (catalog.Vocabulary.Resolve: the fast mode, the files, the fields,
// the continuation, the free plan, the frames and the length, the defaults)
// and prices it as the site's quote does: one result first, then each job
// of n results the count makes. A free variant makes one result a job, as
// the site's press splits it (internal/api, atOnce).
func (a *API) price(r *http.Request, user int64, c *catalogView, x *asked, p payer, cands []*candidate) error {
	var specs []api.RunSpec
	var who []*candidate
	for _, cd := range cands {
		if cd.refusal != nil {
			continue
		}
		run := catalog.Run{Fields: x.fields, Files: x.runFiles(cd.m)}
		if x.cont != nil {
			run.Continues = x.cont.c.ProviderJobID
		}
		if cd.free {
			run.Free = cd.plan
		}
		rs, err := a.cfg.Vocabulary.Resolve(c.models, cd.m, cd.of, run)
		var fe *catalog.FieldError
		switch {
		case errors.As(err, &fe):
			cd.refusal = fromField(fe)
			continue
		case err != nil:
			return err
		}
		cd.rs, cd.m, cd.of = rs, rs.Model, rs.Offer
		cd.settings = withoutContinue(rs.Settings)
		specs = append(specs, x.spec(cd, cd.settings))
		who = append(who, cd)
	}
	if len(specs) == 0 {
		return nil
	}
	quoted, err := a.cfg.Jobs.QuoteRuns(r, user, specs)
	if err != nil {
		return err
	}
	type ask struct {
		cd *candidate
		n  int
	}
	var more []api.RunSpec
	var asks []ask
	for i, cd := range who {
		cd.single = quoted[i]
		if q := quoted[i].Refusal; q != nil {
			cd.refusal = fromSite(q)
		}
		cd.sizes = cd.rs.Jobs
		if cd.single.Estimate.Free {
			cd.sizes = slices.Repeat([]int{1}, x.count)
		}
		seen := map[int]bool{}
		for _, n := range cd.sizes {
			if n == 1 || seen[n] {
				continue
			}
			seen[n] = true
			more = append(more, x.spec(cd, withN(cd.settings, n)))
			asks = append(asks, ask{cd, n})
		}
	}
	byN := map[*candidate]map[int]api.Quoted{}
	if len(more) > 0 {
		extra, err := a.cfg.Jobs.QuoteRuns(r, user, more)
		if err != nil {
			return err
		}
		for i, k := range asks {
			if byN[k.cd] == nil {
				byN[k.cd] = map[int]api.Quoted{}
			}
			byN[k.cd][k.n] = extra[i]
		}
	}
	for _, cd := range who {
		cd.jobs = make([]api.Quoted, len(cd.sizes))
		parts := make([]price.Estimate, len(cd.sizes))
		for j, n := range cd.sizes {
			q := cd.single
			if n > 1 {
				q = byN[cd][n]
				if q.Refusal != nil && cd.refusal == nil {
					cd.refusal = fromSite(q.Refusal)
				}
			}
			cd.jobs[j], parts[j] = q, q.Estimate
		}
		cd.est = floorFor(price.Sum(parts...), x, cd.m)
		if cd.free && cd.refusal == nil && !cd.plan.Unmetered && p.usage != nil {
			if m := meterOf(*p.usage, cd.m.Kind); m.Left() < x.count {
				cd.refusal = slotsShort(m, cd.m.Kind, x.count)
			}
		}
	}
	return nil
}

// withN is settings with the job's n, the results it makes.
func withN(settings map[string]any, n int) map[string]any {
	out := maps.Clone(settings)
	out["n"] = float64(n)
	return out
}

// withoutContinue is settings less each provider's continuation, which the
// site's job path fills from the job a run continues (RunSpec.Continues).
func withoutContinue(settings map[string]any) map[string]any {
	out := maps.Clone(settings)
	for _, name := range catalog.ContinueSettings() {
		delete(out, name)
	}
	return out
}

// runFiles are the run's files as the catalog resolves them, in the order
// sent; a clip of unknown length is the shortest the model takes
// (clipFloor).
func (x *asked) runFiles(m catalog.Model) []catalog.RunFile {
	out := make([]catalog.RunFile, len(x.inputs))
	for i, in := range x.inputs {
		f := catalog.RunFile{Role: in.in.Role, Media: in.media}
		if in.asset != nil {
			as := in.asset
			f.Width, f.Height, f.Seconds, f.Bytes, f.FPS = as.Width, as.Height, as.Seconds, as.Bytes, as.FPS
		} else {
			meta := in.in.Meta
			f.Width, f.Height, f.Seconds, f.Bytes, f.FPS = meta.Width, meta.Height, meta.Seconds, meta.Bytes, meta.FPS
			if in.unmeasured() {
				f.Seconds = clipFloor(m, in.in.Role)
			}
		}
		out[i] = f
	}
	return out
}

// spec is the run on the candidate's offer as the composer would ask for
// it, with these settings and the files in the order the job takes them.
func (x *asked) spec(cd *candidate, settings map[string]any) api.RunSpec {
	s := api.RunSpec{Offer: cd.of.ID, Prompt: x.req.Prompt, Settings: wire(settings), Free: cd.free}
	for _, i := range cd.rs.Order {
		in := x.inputs[i]
		if in.asset != nil {
			s.Inputs = append(s.Inputs, in.asset.ID)
			continue
		}
		meta := api.FileMeta(*in.in.Meta)
		if in.unmeasured() {
			// Priced at the least it can be: the shortest clip the model
			// takes (clipFloor); the estimate says so (floorFor).
			meta.Seconds = clipFloor(cd.m, in.in.Role)
		}
		s.Files = append(s.Files, meta)
	}
	if x.cont != nil {
		s.Continues = x.cont.job
	}
	return s
}

// shortestClip stands for the length of a clip of a model that takes clips
// of any length: a hundredth of a second, the finest the price counts.
const shortestClip = 0.01

// clipFloor is the shortest clip the model takes in the role: as the
// source of an edit, or as a reference.
func clipFloor(m catalog.Model, role string) float64 {
	least := 0.0
	switch r := m.Traits.References; {
	case role == agentapi.RoleSource && m.Traits.SourceVideo != nil:
		least = m.Traits.SourceVideo.MinSeconds
	case r != nil && r.VideoClip != nil:
		least = r.VideoClip.MinSeconds
	}
	return max(least, shortestClip)
}

// floorFor makes the estimate of a run with clips of unknown length the
// least it can cost, from, with a note naming those inputs: each is priced
// at the shortest clip the model takes, and the price is exact once the
// files are uploaded and measured. An estimate of unknown kind, or a free
// one, stays as it is.
func floorFor(e price.Estimate, x *asked, m catalog.Model) price.Estimate {
	var names []string
	least := 0.0
	for _, in := range x.inputs {
		if in.unmeasured() {
			names = append(names, fmt.Sprintf("inputs[%d]", in.at))
			least = clipFloor(m, in.in.Role)
		}
	}
	if len(names) == 0 || e.Kind == price.Unknown || e.Free {
		return e
	}
	e.Kind, e.MaxUSD = price.From, e.USD
	if e.ListUSD > 0 {
		e.ListMaxUSD = e.ListUSD
	}
	verb, them := "has", "the file is"
	if len(names) > 1 {
		verb, them = "have", "the files are"
	}
	at := "at the shortest clip the model takes"
	if least > shortestClip {
		at += " (" + strconv.FormatFloat(least, 'f', -1, 64) + " s)"
	}
	note := fmt.Sprintf("%s %s no seconds in meta, so the price is the least it can be, %s; it is exact once %s uploaded",
		strings.Join(names, " and "), verb, at, them)
	if e.Note != "" {
		note = e.Note + "; " + note
	}
	e.Note = note
	return e
}

func meterOf(u free.Usage, kind catalog.Kind) free.Meter {
	if kind == catalog.Video {
		return u.Videos
	}
	return u.Images
}

func plural(kind catalog.Kind, n int) string {
	word := "picture"
	if kind == catalog.Video {
		word = "video"
	}
	if n == 1 {
		return word
	}
	return word + "s"
}

// slotsShort is free_limit for a run that asks more results than the
// person has free slots left: each result takes one.
func slotsShort(m free.Meter, kind catalog.Kind, count int) *refusal {
	e := newRefusal(http.StatusTooManyRequests, codeFreeLimit,
		fmt.Sprintf("%d free %s left, and the run asks %d; ask for fewer, or pay with a key", m.Left(), plural(kind, m.Left()), count))
	e.body.Extra = map[string]json.RawMessage{
		"kind":           jsonOf(string(kind)),
		"limit":          jsonOf(m.Limit),
		"window_seconds": jsonOf(int64(m.Window.Seconds())),
	}
	if !m.FreesAt.IsZero() {
		at := m.FreesAt.UTC()
		e.body.FreesAt = &at
	}
	return e
}

// wire is settings as the site's request carries them, decoded from JSON:
// a list is []any and a number float64, so the site's checks read them as
// they read its own.
func wire(settings map[string]any) map[string]any {
	out := map[string]any{}
	if b, err := json.Marshal(settings); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func jsonOf(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// choose picks the payer among the candidates, as docs/agents.md, Paying,
// says auto does; a source named, or a continuation, has one candidate.
func (a *API) choose(c *catalogView, x *asked, p payer, cands []*candidate) (*planned, *refusal, error) {
	pl := &planned{x: x, usage: p.usage}
	if x.pay != agentapi.PayAuto || x.cont != nil {
		cd := cands[0]
		if !cd.fits() {
			return nil, withSupport(c, x, cd.refusal), nil
		}
		pl.cd, pl.refusal = cd, cd.refusal
		if x.pay == agentapi.PayAuto {
			pl.why = fmt.Sprintf("a run that goes on from a video is paid by %s, which made it, on your key", catalog.ProviderName(cd.source))
		}
		return pl, nil, nil
	}

	var freeCd *candidate
	var ready []*candidate
	for _, cd := range cands {
		switch {
		case cd.free:
			freeCd = cd
		case cd.connected() && cd.refusal == nil:
			ready = append(ready, cd)
		}
	}
	if freeCd != nil && freeCd.refusal == nil {
		pl.cd, pl.why = freeCd, freeWhy(freeCd, x, p.usage)
		return pl, nil, nil
	}
	if len(ready) > 0 {
		slices.SortStableFunc(ready, byPayer)
		pl.cd, pl.why = ready[0], keyWhy(ready, freeCd)
		return pl, nil, nil
	}

	// Nothing can pay now. A free slot that comes back is the nearest way.
	if freeCd != nil && freeCd.refusal != nil && (freeCd.refusal.body.Code == codeFreeLimit || freeCd.refusal.body.Code == "free_closed") {
		pl.cd, pl.refusal = freeCd, freeCd.refusal
		return pl, nil, nil
	}
	// The sources that could, once connected.
	var could []*candidate
	for _, cd := range cands {
		if !cd.free && cd.fits() {
			could = append(could, cd)
		}
	}
	if len(could) == 0 {
		for _, cd := range cands {
			if !cd.free {
				return nil, withSupport(c, x, cd.refusal), nil
			}
		}
		return nil, withSupport(c, x, freeCd.refusal), nil
	}
	slices.SortStableFunc(could, byPayer)
	var sources []string
	var names []any
	for _, cd := range could {
		sources = append(sources, cd.source)
		names = append(names, catalog.ProviderName(cd.source))
	}
	msg := "connect a key for " + orWords(names) + " to run this"
	if slices.ContainsFunc(could, func(cd *candidate) bool { return cd.conn != nil }) {
		msg = "no key of yours can pay for this run: connect or replace a key for " + orWords(names)
	}
	if freeCd != nil {
		msg += "; " + freeNot(freeCd)
	}
	e := newRefusal(http.StatusPaymentRequired, agentapi.ErrNoPayer, msg)
	e.body.Sources = sources
	pl.cd, pl.refusal = could[0], e
	return pl, nil, nil
}

// byPayer orders the keys auto may choose: those without a problem first,
// then the cheaper, then a maker's own API before OpenRouter.
func byPayer(p, q *candidate) int {
	if p.healthy() != q.healthy() {
		if p.healthy() {
			return -1
		}
		return 1
	}
	switch {
	case cheaper(p.est, q.est):
		return -1
	case cheaper(q.est, p.est):
		return 1
	}
	return cmp.Compare(sourceRank(p.source), sourceRank(q.source))
}

// freeWhy says why auto chose the free allowance.
func freeWhy(cd *candidate, x *asked, u *free.Usage) string {
	switch {
	case cd.plan.Unmetered:
		return "the free allowance covers this run, and this model takes no free slot"
	case u == nil:
		return "the free allowance covers this run"
	}
	m := meterOf(*u, cd.m.Kind)
	return fmt.Sprintf("the free allowance covers this run: %d of %d free %s left after it", m.Left()-x.count, m.Limit, plural(cd.m.Kind, m.Limit))
}

// keyWhy says why auto chose the first of ready.
func keyWhy(ready []*candidate, freeCd *candidate) string {
	best := ready[0]
	name := catalog.ProviderName(best.source)
	var s string
	switch {
	case !best.healthy():
		s = fmt.Sprintf("no key of yours without a problem can run this; your %s key is marked %s, and a run is how that gets fixed", name, best.conn.Status)
	case len(ready) == 1 || !ready[1].healthy():
		s = fmt.Sprintf("your %s key is the only one of yours that can run this", name)
	case !cheaper(best.est, ready[1].est):
		s = fmt.Sprintf("%s costs the same as %s here, and a maker's own API comes first", name, catalog.ProviderName(ready[1].source))
	default:
		s = fmt.Sprintf("%s is the cheapest of your keys for this run", name)
	}
	if freeCd != nil {
		s += "; " + freeNot(freeCd)
	}
	return s
}

// freeNot says why the free allowance does not pay.
func freeNot(cd *candidate) string {
	if cd.refusal == nil {
		return "the free allowance would"
	}
	switch cd.refusal.body.Code {
	case codeFreeLimit:
		return "the free allowance has no slot left for it"
	case "free_closed":
		return "the free allowance is closed for now"
	}
	return "the free allowance does not take this run as asked"
}

// withSupport names, with an unsupported_field of a field the model does
// not have at all, the models of its kind that have it.
func withSupport(c *catalogView, x *asked, e *refusal) *refusal {
	field := e.body.Field
	if e.body.Code != agentapi.ErrUnsupportedField || field == "" {
		return e
	}
	has := func(vw *view) bool {
		return slices.ContainsFunc(vw.offers, func(o offerView) bool {
			_, ok := o.om.Field(field)
			return ok
		})
	}
	if has(x.vw) {
		return e
	}
	var ids []string
	for _, vw := range c.views {
		if vw.m.Kind == x.vw.m.Kind && vw.m.Traits.FastOf == "" && has(vw) {
			ids = append(ids, vw.m.ID)
		}
	}
	slices.Sort(ids)
	out := *e
	out.body.SupportedBy = ids
	return &out
}

// plan is the run as the agent API describes it: every field and where its
// value came from, the payer, the price and the jobs.
func (pl *planned) plan(v catalog.Vocabulary) agentapi.Plan {
	x, cd := pl.x, pl.cd
	out := agentapi.Plan{
		Model: x.vw.m.ID, Kind: string(x.vw.m.Kind), Count: x.count, Jobs: len(cd.sizes),
		Inputs: x.req.Inputs, CardVersion: x.vw.card.CardVersion,
		Payer: agentapi.Payer{Source: cd.source, Offer: cd.of.ID, Why: pl.why},
	}
	if cd.conn != nil {
		out.Payer.Last4 = cd.conn.Last4
	}
	if cd.free {
		out.Estimate = agentapi.Estimate{Kind: agentapi.EstimateExact, Label: "free"}
		if !cd.plan.Unmetered && pl.usage != nil {
			m := meterOf(*pl.usage, cd.m.Kind)
			left := max(m.Left()-x.count, 0)
			out.Payer.FreeLeft, out.Payer.FreeLimit = &left, m.Limit
			if !m.FreesAt.IsZero() {
				at := m.FreesAt.UTC()
				out.Payer.FreesAt = &at
			}
		}
	} else {
		out.Estimate = estimateOf(cd.est)
	}
	if pl.refusal != nil {
		body := pl.refusal.body
		out.Refusal = &body
	}
	out.Fields, out.Unused = resolved(cd)
	return out
}

// resolved is each field the run sends, with its value and where it came
// from, and the offer's fields framy sends nothing for, as the catalog
// resolved them.
func resolved(cd *candidate) ([]agentapi.ResolvedField, []string) {
	fields := make([]agentapi.ResolvedField, 0, len(cd.rs.Fields))
	for _, f := range cd.rs.Fields {
		fields = append(fields, agentapi.ResolvedField{Name: f.Name, Value: f.Value, SetBy: f.SetBy})
	}
	return fields, cd.rs.Unused
}

// refusedPlan is a plan of a model the run cannot go on, for a compare:
// what was asked and why not.
func refusedPlan(model string, x agentapi.RunRequest, e *refusal) agentapi.Plan {
	body := e.body
	count := 1
	if n, ok := x.Fields[agentapi.FieldCount].(float64); ok && n >= 1 && n == math.Trunc(n) {
		count = int(n)
	}
	return agentapi.Plan{Model: model, Kind: x.Kind, Fields: []agentapi.ResolvedField{}, Inputs: x.Inputs, Count: count, Refusal: &body}
}

// errorOf is the answer to an error of resolve: the site's own refusal of
// framy's failure, logged already, or one of the agent API's.
func (a *API) errorOf(w http.ResponseWriter, r *http.Request, err error) {
	var site *api.Refusal
	if errors.As(err, &site) {
		fromSite(site).write(w)
		return
	}
	a.internal(w, r, err)
}
