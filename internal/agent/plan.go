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
	"github.com/asterfield-dev/framy/internal/voices"
)

// candidate is one way to pay a run: a source and the offer it runs on,
// resolved by the catalog (catalog.Vocabulary.Resolve), then priced and
// checked by the site's quote, job by job.
type candidate struct {
	// x is the run asked.
	x      *asked
	source string
	// m and of are the model and offer the run goes to: the fast model's
	// for fast, once resolved.
	m  catalog.Model
	of catalog.Offer
	// conn is the person's key at the source; nil for free and for a
	// source they have not connected.
	conn *keys.Connection
	free bool
	// plan is the offer's free plan, when hasPlan. asKey: the free
	// allowance does not take the run as asked (not_free), so it is
	// resolved and priced as a run on a key would be, and its refusal says
	// why it is not free.
	plan    free.Plan
	hasPlan bool
	asKey   bool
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
	x, bad, err := a.readRun(r, user, c, p, req, quote)
	if err != nil || bad != nil {
		return nil, bad, err
	}
	pls, bads, err := a.settle(r, user, c, p, []*asked{x})
	if err != nil {
		return nil, nil, err
	}
	return pls[0], bads[0], nil
}

// settle resolves runs read: the ways each may be paid, all priced by one
// quote of the site's (and one more for jobs of several results), and the
// payer of each. Each run has its plan or its refusal.
func (a *API) settle(r *http.Request, user int64, c *catalogView, p payer, xs []*asked) ([]*planned, []*refusal, error) {
	pls := make([]*planned, len(xs))
	bads := make([]*refusal, len(xs))
	byRun := make([][]*candidate, len(xs))
	var all []*candidate
	for i, x := range xs {
		cands, bad := a.candidates(c, p, x)
		if bad != nil {
			bads[i] = bad
			continue
		}
		byRun[i] = cands
		all = append(all, cands...)
	}
	if err := a.price(r, user, c, p, all); err != nil {
		return nil, nil, err
	}
	for i, x := range xs {
		if bads[i] == nil {
			pls[i], bads[i] = a.choose(c, x, p, byRun[i])
		}
	}
	return pls, bads, nil
}

// candidates are the ways the run may be paid, as the source asked allows:
// for auto the free allowance and each offer of the model, connected or
// not; for a source named, its offer alone; for a continuation, the
// provider that made the video.
func (a *API) candidates(c *catalogView, p payer, x *asked) ([]*candidate, *refusal) {
	m := x.vw.m
	var out []*candidate
	add := func(source string, of catalog.Offer, isFree bool) {
		cd := &candidate{x: x, source: source, m: m, of: of, free: isFree}
		if !isFree {
			if conn, ok := p.conns[of.Provider]; ok {
				cd.conn = &conn
			}
		}
		out = append(out, cd)
	}
	offers := x.vw.offers
	if x.voiceAt != "" {
		// A kept voice speaks only at the provider that keeps it.
		offers = slices.DeleteFunc(slices.Clone(offers), func(o offerView) bool { return o.of.Provider != x.voiceAt })
		if len(offers) == 0 {
			return nil, badValue("custom_voice", fmt.Sprintf("the voice is kept at %s, which does not run %s", catalog.ProviderName(x.voiceAt), m.ID))
		}
	}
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
		// An offer of no plan is priced as a key's and refused by the
		// site's quote, as POST /api/jobs refuses it: not_free.
		add(agentapi.PayFree, of, true)
	case x.pay != agentapi.PayAuto:
		i := slices.IndexFunc(offers, func(o offerView) bool { return o.source == x.pay })
		if i < 0 {
			if catalog.NeedsImageVideo(x.pay, m.Kind) && !p.allows(x.pay, m.Kind) && x.raw != nil && x.raw.hasOffer(x.pay) {
				return nil, p.needsPlan()
			}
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
			cd.plan, cd.hasPlan = free.PlanOf(cd.of.ID)
		}
	}
	return out, nil
}

// price resolves each candidate's run on its offer in the composer's order
// (catalog.Vocabulary.Resolve: the fast mode, the files, the fields, the
// continuation, the free plan, the frames and the length, the defaults)
// and prices them all as the site's quote does, in one call: one result
// first, then, in one more call, each job of n results a count makes. A
// free variant makes one result a job, as the site's press splits it
// (internal/api, atOnce). A free run the allowance does not take is
// resolved and priced as a key's, with not_free as its refusal.
func (a *API) price(r *http.Request, user int64, c *catalogView, p payer, cands []*candidate) error {
	var specs []api.RunSpec
	var who []*candidate
	for _, cd := range cands {
		if cd.refusal != nil {
			continue
		}
		x := cd.x
		run := catalog.Run{Fields: x.fields, Files: x.runFiles(cd.m), OwnVoice: x.voiceAt != ""}
		if x.cont != nil {
			run.Continues = x.cont.c.ProviderJobID
		}
		if cd.free && cd.hasPlan {
			run.Free = cd.plan
		}
		rs, err := resolveOffer(a.cfg.Vocabulary, c.models, cd.m, cd.of, run)
		var fe *catalog.FieldError
		if cd.free && errors.As(err, &fe) && fe.Code == catalog.CodeNotFree {
			cd.refusal, cd.asKey = fromField(fe), true
			run.Free = nil
			rs, err = resolveOffer(a.cfg.Vocabulary, c.models, cd.m, cd.of, run)
		}
		switch {
		case errors.As(err, &fe):
			cd.refusal = fromField(fe)
			continue
		case err != nil:
			return err
		}
		if cd.free && !cd.hasPlan {
			cd.asKey = true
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
		if q := quoted[i].Refusal; q != nil && cd.refusal == nil {
			cd.refusal = fromSite(q)
		}
		cd.sizes = cd.rs.Jobs
		if cd.single.Estimate.Free {
			cd.sizes = slices.Repeat([]int{1}, cd.x.count)
		}
		seen := map[int]bool{}
		for _, n := range cd.sizes {
			if n == 1 || seen[n] {
				continue
			}
			seen[n] = true
			more = append(more, cd.x.spec(cd, withN(cd.settings, n)))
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
		cd.est = floorFor(price.Sum(parts...), cd.x, cd.m)
		if hasAudioSecs(cd.rs.Count.AudioSecs) && !cd.single.Estimate.Free {
			audioEst := priceOf(cd.rs, cd.x.runFiles(cd.m), cd.x.req.Prompt)
			if audioEst.Kind != price.Unknown && (cd.est.Kind == price.Unknown || (cd.m.Kind == catalog.Video && cd.est.Kind == price.UpTo && audioEst.Kind == price.Exact)) {
				cd.est = floorFor(audioEst, cd.x, cd.m)
			}
		}
		if cd.free && cd.refusal == nil && !cd.plan.Unmetered && p.usage != nil {
			if m := meterOf(*p.usage, cd.m.Kind); m.Left() < cd.x.count {
				cd.refusal = slotsShort(m, cd.m.Kind, cd.x.count)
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
				f.Seconds = clipFloor(m, in.in.Role, in.media)
			}
		}
		out[i] = f
	}
	return out
}

// spec is the run on the candidate's offer as the composer would ask for
// it, with these settings and the files in the order the job takes them.
func (x *asked) spec(cd *candidate, settings map[string]any) api.RunSpec {
	// A free run of an offer with no plan goes to the site's quote as
	// free, which prices it as a key's and refuses it (not_free); one the
	// plan does not take goes as a key's.
	s := api.RunSpec{Offer: cd.of.ID, Prompt: x.req.Prompt, Settings: wire(settings), Free: cd.free && (!cd.hasPlan || !cd.asKey)}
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
			meta.Seconds = clipFloor(cd.m, in.in.Role, in.media)
		}
		s.Files = append(s.Files, meta)
	}
	if x.cont != nil {
		s.Continues = x.cont.job
	}
	s.CustomVoice, s.VoiceConsent = x.req.CustomVoice, x.req.VoiceConsent
	return s
}

// shortestClip stands for the length of a clip of a model that takes clips
// of any length: a hundredth of a second, the finest the price counts.
const shortestClip = 0.01

// clipFloor is the shortest clip the model takes in the role: as the
// source of an edit, or as a reference.
func clipFloor(m catalog.Model, role, media string) float64 {
	least := 0.0
	switch r := m.Traits.References; {
	case media == "audio" && r != nil && r.AudioClip != nil:
		least = r.AudioClip.MinSeconds
	case role == agentapi.RoleSource && m.Traits.SourceVideo != nil:
		least = m.Traits.SourceVideo.MinSeconds
	case r != nil && r.VideoClip != nil:
		least = r.VideoClip.MinSeconds
	}
	return max(least, shortestClip)
}

func hasAudioSecs(secs []float64) bool {
	return slices.ContainsFunc(secs, func(s float64) bool { return s > 0 })
}

// floorFor makes the estimate of a run with clips of unknown length the
// least it can cost, from, with a note naming those inputs and the length
// each is priced at: the shortest clip the model takes in its role. The
// price is exact once the files are uploaded and measured. An estimate of
// unknown kind, or a free one, stays as it is.
func floorFor(e price.Estimate, x *asked, m catalog.Model) price.Estimate {
	var names []string
	for _, in := range x.inputs {
		if in.unmeasured() {
			name := fmt.Sprintf("inputs[%d]", in.at)
			if least := clipFloor(m, in.in.Role, in.media); least > shortestClip {
				name += " (" + strconv.FormatFloat(least, 'f', -1, 64) + " s)"
			}
			names = append(names, name)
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
	note := fmt.Sprintf("%s %s no seconds in meta, so the price is the least it can be, at the shortest clip the model takes; it is exact once %s uploaded",
		strings.Join(names, " and "), verb, them)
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
	switch kind {
	case catalog.Video:
		word = "video"
	case catalog.Speech:
		word = "voice"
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
func (a *API) choose(c *catalogView, x *asked, p payer, cands []*candidate) (*planned, *refusal) {
	pl := &planned{x: x, usage: p.usage}
	if x.pay != agentapi.PayAuto || x.cont != nil {
		cd := cands[0]
		if !cd.fits() {
			return nil, withSupport(c, p, x, cd.refusal)
		}
		pl.cd, pl.refusal = cd, cd.refusal
		if x.pay == agentapi.PayAuto {
			pl.why = fmt.Sprintf("a run that goes on from a video is paid by %s, which made it, on your key", catalog.ProviderName(cd.source))
		}
		return pl, nil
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
		return pl, nil
	}
	if len(ready) > 0 {
		slices.SortStableFunc(ready, byPayer)
		pl.cd, pl.why = ready[0], keyWhy(ready, freeCd)
		return pl, nil
	}

	// Nothing can pay now. A free slot that comes back is the nearest way;
	// the keys that could pay once replaced are named beside it.
	passed := passedOver(cands)
	if freeCd != nil && freeCd.refusal != nil && (freeCd.refusal.body.Code == codeFreeLimit || freeCd.refusal.body.Code == codeFreeClosed) {
		e := *freeCd.refusal
		if len(passed) > 0 {
			e.body.Keys = keysOf(passed)
			e.body.Message += "; a key could pay once you " + orWords(todo(passed))
		}
		pl.cd, pl.refusal = freeCd, &e
		return pl, nil
	}
	// The sources that could, once connected or replaced.
	var could []*candidate
	for _, cd := range cands {
		if !cd.free && cd.fits() {
			could = append(could, cd)
		}
	}
	if len(could) == 0 {
		for _, cd := range cands {
			if !cd.free {
				return nil, withSupport(c, p, x, cd.refusal)
			}
		}
		return nil, withSupport(c, p, x, freeCd.refusal)
	}
	slices.SortStableFunc(could, byPayer)
	var sources []string
	var names []any
	for _, cd := range could {
		sources = append(sources, cd.source)
		names = append(names, catalog.ProviderName(cd.source))
	}
	msg := "connect a key for " + orWords(names) + " to run this"
	if len(passed) > 0 {
		msg = "no key of yours can pay for this run: " + orWords(todo(could))
	}
	if freeCd != nil {
		msg += "; " + freeNot(freeCd)
	}
	e := newRefusal(http.StatusPaymentRequired, agentapi.ErrNoPayer, msg)
	e.body.Sources, e.body.Keys = sources, keysOf(passed)
	pl.cd, pl.refusal = could[0], e
	return pl, nil
}

// passedOver are the person's keys that could pay the run as asked, but
// not now: one the provider refused (invalid), or one the site's check
// refuses.
func passedOver(cands []*candidate) []*candidate {
	var out []*candidate
	for _, cd := range cands {
		if !cd.free && cd.conn != nil && cd.fits() && (!cd.connected() || cd.refusal != nil) {
			out = append(out, cd)
		}
	}
	return out
}

// keysOf are the keys of candidates, each with its status.
func keysOf(cands []*candidate) []agentapi.KeyState {
	var out []agentapi.KeyState
	for _, cd := range cands {
		if cd.conn != nil {
			out = append(out, agentapi.KeyState{Source: cd.source, Last4: cd.conn.Last4, Status: string(cd.conn.Status)})
		}
	}
	return out
}

// todo says what the person does for each source to pay: connect a key, or
// replace the one they have, naming its status.
func todo(cands []*candidate) []any {
	var out []any
	for _, cd := range cands {
		name := catalog.ProviderName(cd.source)
		if cd.conn == nil {
			out = append(out, "connect "+name)
			continue
		}
		out = append(out, fmt.Sprintf("replace your %s key (%s)", name, cd.conn.Status))
	}
	return out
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
	case codeFreeClosed:
		return "the free allowance is closed for now"
	}
	if cd.refusal.body.Code == catalog.CodeNotFree && cd.refusal.body.Message != "" {
		return "the free allowance does not take this run: " + cd.refusal.body.Message
	}
	return "the free allowance does not take this run as asked"
}

// withSupport names, with an unsupported_field of a field the model does
// not have at all, the models of its kind that have it.
func withSupport(c *catalogView, p payer, x *asked, e *refusal) *refusal {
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
	for _, raw := range c.views {
		vw := raw.forPayer(p)
		if vw != nil && vw.m.Kind == x.vw.m.Kind && vw.m.Traits.FastOf == "" && has(vw) {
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
	if cd.free && !cd.asKey {
		out.Estimate = agentapi.Estimate{Kind: agentapi.EstimateExact, Label: "free"}
	} else {
		out.Estimate = estimateOf(cd.est)
	}
	if cd.free && cd.hasPlan {
		if !cd.plan.Unmetered && pl.usage != nil {
			m := meterOf(*pl.usage, cd.m.Kind)
			left := max(m.Left()-x.count, 0)
			out.Payer.FreeLeft, out.Payer.FreeLimit = &left, m.Limit
			if !m.FreesAt.IsZero() {
				at := m.FreesAt.UTC()
				out.Payer.FreesAt = &at
			}
		}
	}
	if pl.refusal != nil {
		body := pl.refusal.body
		out.Refusal = &body
	}
	out.Fields, out.Unused = resolved(cd)
	if x.speaksAnother() {
		out.Consent = &agentapi.ConsentWording{ConsentVersion: voices.ConsentVersion, ConsentText: voices.ConsentText}
	}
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
