// SPDX-License-Identifier: Apache-2.0
package api

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/i18n"
)

// catalogCache keeps the catalog between reads of the database. The sync
// saves it once an hour, and every quote reads it, so the composer asking
// for prices as a person types costs no query.
type catalogCache struct {
	ttl time.Duration

	mu       sync.Mutex
	models   []catalog.Model
	byOffer  map[string]int // offer id -> index in models
	typical  map[string]int // offer id -> typical seconds of a run
	syncedAt time.Time
	readAt   time.Time
}

// get returns the catalog, from memory while it is fresh. A failed read
// keeps nothing, so the next request asks again.
func (c *catalogCache) get(ctx context.Context, store Store, now time.Time) ([]catalog.Model, map[string]int, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.models != nil && now.Sub(c.readAt) < c.ttl {
		return c.models, c.byOffer, c.syncedAt, nil
	}
	models, err := store.Catalog(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	synced, err := store.CatalogSyncedAt(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	if models == nil {
		models = []catalog.Model{}
	}
	typical, err := store.TypicalSeconds(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	by := map[string]int{}
	for i, m := range models {
		for _, of := range m.Offers {
			by[of.ID] = i
		}
	}
	c.models, c.byOffer, c.typical, c.syncedAt, c.readAt = models, by, typical, synced, now
	return models, by, synced, nil
}

// typicalSeconds is how long a run of each offer typically takes, as the
// last get read it.
func (c *catalogCache) typicalSeconds() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.typical
}

// offer finds an offer that is on and shown, with its model.
func offerIn(models []catalog.Model, by map[string]int, id string) (catalog.Model, catalog.Offer, bool) {
	i, ok := by[id]
	if !ok {
		return catalog.Model{}, catalog.Offer{}, false
	}
	m := models[i]
	for _, of := range m.Offers {
		if of.ID == id {
			return m, of, true
		}
	}
	return catalog.Model{}, catalog.Offer{}, false
}

// catalogJSON is the answer of GET /api/catalog.
type catalogJSON struct {
	// SyncedAt is when the sync last saved the catalog; absent before the
	// first.
	SyncedAt *time.Time         `json:"synced_at,omitempty"`
	Models   []catalogModelJSON `json:"models"`
	// Recommend lists by situation the models the picker suggests first,
	// best first: image, many_photos, video, video_edit and speech.
	Recommend map[string][]string `json:"recommend"`
	Free      freeJSON            `json:"free"`
	// GIFSheet are the limits of the sheet a GIF of GPT Image 2.6 is drawn
	// on (catalog.GIFFits), for the composer to offer the frame sizes that
	// fit as the server checks them.
	GIFSheet gifSheetJSON `json:"gif_sheet"`
}

type gifSheetJSON struct {
	MinPixels int `json:"min_pixels"`
	MaxPixels int `json:"max_pixels"`
	MaxSide   int `json:"max_side"`
	MaxRatio  int `json:"max_ratio"`
}

// catalogModelJSON is a model as the picker shows it. The price hints of the
// overlay stay on the server: a price comes from POST /api/quote.
type catalogModelJSON struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Maker string `json:"maker"`
	// Mark is the site's own mark for the model where it is not its maker's.
	Mark        string `json:"mark,omitempty"`
	Description string `json:"description,omitempty"`
	// Note is a line on the variant in the person's language, absent where
	// framy has none.
	Note     string `json:"note,omitempty"`
	Featured bool   `json:"featured"`
	Free     bool   `json:"free"`
	// Family is the model's place in the picker's rows; absent for a model
	// that is a row of its own.
	Family *catalog.Family `json:"family,omitempty"`
	// FastOf: the model is a faster mode of that one and is shown as its
	// switch; Fast names a model's faster mode.
	FastOf string `json:"fast_of,omitempty"`
	Fast   string `json:"fast,omitempty"`
	// EditOf: the model is another's edit of a clip, run in its place when
	// a clip to edit is attached; Edit names a model's edit. ExtendOf and
	// Extend are the same for extending a clip.
	EditOf   string `json:"edit_of,omitempty"`
	Edit     string `json:"edit,omitempty"`
	ExtendOf string `json:"extend_of,omitempty"`
	Extend   string `json:"extend,omitempty"`
	// Deprecated: the maker said the model goes away, on ShutsDown when it
	// gave a day, in favour of Successor when it named one.
	Deprecated bool               `json:"deprecated,omitempty"`
	ShutsDown  string             `json:"shuts_down,omitempty"`
	Successor  string             `json:"successor,omitempty"`
	Traits     traitsJSON         `json:"traits"`
	Offers     []catalogOfferJSON `json:"offers"`
}

// traitsJSON is what the overlay knows of a model and the composer needs.
type traitsJSON struct {
	Effort      *catalog.Effort      `json:"effort,omitempty"`
	References  *catalog.References  `json:"references,omitempty"`
	SourceVideo *catalog.SourceVideo `json:"source_video,omitempty"`
	PicksLength *catalog.Length      `json:"picks_length,omitempty"`
	Continue    bool                 `json:"continue,omitempty"`
	Faces       string               `json:"faces,omitempty"`
	// Speaking is what a voice model speaks, how it takes the language and
	// how long a voice it makes, from the overlay.
	Speaking *catalog.Speaking `json:"speaking,omitempty"`
}

// catalogOfferJSON is the model at one provider.
type catalogOfferJSON struct {
	ID              string                   `json:"id"`
	Provider        string                   `json:"provider"`
	ProviderModelID string                   `json:"provider_model_id"`
	InputModalities []string                 `json:"input_modalities"`
	Params          map[string]catalog.Param `json:"params"`
	// Defaults are the values a setting takes when nobody chose one, with no
	// file attached; a quote says them for the files it is given.
	Defaults map[string]any `json:"defaults"`
	// ExpiresOn is the day OpenRouter says the model leaves.
	ExpiresOn string `json:"expires_on,omitempty"`
	// Discount is the share OpenRouter takes off the listed price, when
	// every route of the offer has the same one; a quote says the exact
	// figure for a run.
	Discount float64 `json:"discount,omitempty"`
	// Inputs is how many pictures, videos and sounds one run takes, and how
	// long a clip may be.
	Inputs catalog.Inputs `json:"inputs"`
	// TypicalSeconds is how long a run typically takes, from Generate to the
	// result: the offer's runs, else its model's, else its family's of the
	// same tier on its provider; absent until one of them has enough runs
	// to say.
	TypicalSeconds int `json:"typical_seconds,omitempty"`
	// TextLimit is the longest text, in characters, a voice run of the offer
	// takes (catalog.TextLimit); absent for a picture or a video.
	TextLimit int `json:"text_limit,omitempty"`
}

// freeJSON is the free allowance: how many runs of each kind a window
// allows, and how each free model runs.
type freeJSON struct {
	Images windowJSON     `json:"images"`
	Videos windowJSON     `json:"videos"`
	Plans  []freePlanJSON `json:"plans"`
	// Former are the models the allowance ran before (free.FormerModels): a
	// default model set to one counts as none, so the composer opens on the
	// free model as it did.
	Former []string `json:"former"`
}

type windowJSON struct {
	Limit         int   `json:"limit"`
	WindowSeconds int64 `json:"window_seconds"`
}

// freePlanJSON is one model of the allowance. Settings are locked to these
// values; StartFrame says the run's one optional photo is the video's first
// frame, and MaxSourceSeconds is the longest clip a free edit takes.
type freePlanJSON struct {
	Offer            string         `json:"offer"`
	Kind             string         `json:"kind"`
	MinInputs        int            `json:"min_inputs"`
	MaxInputs        int            `json:"max_inputs"`
	Settings         map[string]any `json:"settings"`
	StartFrame       bool           `json:"start_frame,omitempty"`
	MaxSourceSeconds float64        `json:"max_source_seconds,omitempty"`
	// Unmetered: the plan runs on the model's free variant and takes no
	// slot of the person's (free.Plan.Unmetered). It is listed only while
	// it runs. Open are the settings the person may set on it.
	Unmetered bool     `json:"unmetered,omitempty"`
	Open      []string `json:"open,omitempty"`
}

// catalogRoute is GET /api/catalog: every model the picker may show, for
// anyone. Prices are not here: they follow the settings, and come from
// POST /api/quote. The notes are in the person's language.
func (a *API) catalogRoute(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	models, _, synced, err := a.catalog.get(ctx, a.cfg.Store, a.now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	lang := a.language(ctx, r, a.anyone(r))
	writeJSON(w, http.StatusOK, catalogBody(models, lang, a.catalog.typicalSeconds(), a.wordsOpen(), synced, a.now()))
}

// catalogBody is the answer of GET /api/catalog for the models read, in
// lang: typical are the seconds a run of an offer takes, words whether
// framy's account has free requests left today, and synced when the
// catalog was read from the sources.
func catalogBody(models []catalog.Model, lang string, typical map[string]int, words bool, synced, now time.Time) catalogJSON {
	out := catalogJSON{
		Models: make([]catalogModelJSON, 0, len(models)), Recommend: recommendJSON(models), Free: freeAllowanceJSON(models, words, now),
		GIFSheet: gifSheetJSON{
			MinPixels: catalog.GIFSheetMinPixels, MaxPixels: catalog.GIFSheetMaxPixels,
			MaxSide: catalog.GIFSheetMaxSide, MaxRatio: catalog.GIFSheetMaxRatio,
		},
	}
	if !synced.IsZero() {
		at := synced.UTC()
		out.SyncedAt = &at
	}
	for _, m := range models {
		mj := catalogModelJSON{
			ID: m.ID, Kind: string(m.Kind), Name: m.Name, Maker: m.Maker, Mark: m.Traits.Mark, Description: m.Description,
			Note: noteOf(lang, m.ID), Featured: m.Featured, Free: m.Free,
			Family: m.Traits.Family, FastOf: m.Traits.FastOf, Fast: m.Traits.Fast,
			EditOf: m.Traits.EditOf, Edit: m.Traits.Edit, ExtendOf: m.Traits.ExtendOf, Extend: m.Traits.Extend,
			Traits: traitsJSON{
				Effort: m.Traits.Effort, References: m.Traits.References, SourceVideo: m.Traits.SourceVideo,
				PicksLength: m.Traits.PicksLength, Continue: m.Traits.Continue, Faces: m.Traits.Faces,
				Speaking: m.Traits.Speaking,
			},
			Offers: make([]catalogOfferJSON, 0, len(m.Offers)),
		}
		if d := m.Traits.Deprecated; d != nil {
			mj.Deprecated, mj.ShutsDown, mj.Successor = true, d.ShutsDown, d.Successor
		}
		for _, of := range m.Offers {
			oj := catalogOfferJSON{
				ID: of.ID, Provider: of.Provider, ProviderModelID: of.ProviderModelID,
				InputModalities: nonNilStrings(of.InputModalities), Params: siteParams(of), Defaults: catalog.Defaults(of, 0),
				Discount: sharedDiscount(of.Routes), Inputs: catalog.InputsOf(m, of), TypicalSeconds: typical[of.ID],
				TextLimit: catalog.TextLimit(m, of),
			}
			if of.ExpiresOn != nil {
				oj.ExpiresOn = of.ExpiresOn.Format(time.DateOnly)
			}
			mj.Offers = append(mj.Offers, oj)
		}
		out.Models = append(out.Models, mj)
	}
	return out
}

// siteParams returns the offer's parameters for the website: a copy without
// raw "pcm" in response_format on speech offers that also produce mp3 or wav
// (most OpenRouter speech routes do not know the PCM sample rate, so the site
// hides PCM when another format is available, matching catalog.Vocabulary).
func siteParams(of catalog.Offer) map[string]catalog.Param {
	if of.Params == nil {
		return map[string]catalog.Param{}
	}
	if of.Kind != catalog.Speech {
		return of.Params
	}
	p, ok := of.Params["response_format"]
	if !ok || p.Type != catalog.Enum || !slices.Contains(p.Values, any("pcm")) {
		return of.Params
	}
	var kept []any
	for _, v := range p.Values {
		if v != "pcm" {
			kept = append(kept, v)
		}
	}
	if len(kept) == 0 {
		return of.Params
	}
	out := maps.Clone(of.Params)
	p.Values = kept
	out["response_format"] = p
	return out
}

// noteOf is the model's note in lang: a line of the interface, so it lives
// in i18n under note.<model id>, in every language.
func noteOf(lang, model string) string {
	key := "note." + model
	if !i18n.Has(key) {
		return ""
	}
	return i18n.T(lang, key)
}

// recommendJSON lists the suggested models of each situation by place.
func recommendJSON(models []catalog.Model) map[string][]string {
	type pick struct {
		id    string
		place int
	}
	picks := map[string][]pick{}
	for _, m := range models {
		for sit, place := range m.Traits.Recommend {
			picks[sit] = append(picks[sit], pick{m.ID, place})
		}
	}
	out := map[string][]string{}
	for _, sit := range catalog.Situations {
		list := picks[sit]
		slices.SortFunc(list, func(a, b pick) int { return cmp.Compare(a.place, b.place) })
		out[sit] = make([]string, len(list))
		for i, p := range list {
			out[sit][i] = p.id
		}
	}
	return out
}

// sharedDiscount is the discount every route has, or 0 when they differ.
func sharedDiscount(routes []catalog.Route) float64 {
	if len(routes) == 0 {
		return 0
	}
	d := routes[0].Discount
	for _, r := range routes[1:] {
		if r.Discount != d {
			return 0
		}
	}
	if !catalog.Discounted(d) {
		return 0
	}
	return d
}

// freeAllowanceJSON is the allowance as the site reads it. An unmetered
// plan is listed only while its free variant takes a run of its plan and
// framy's account has free requests left (words), so the site falls back to
// the metered plans by itself.
func freeAllowanceJSON(models []catalog.Model, words bool, now time.Time) freeJSON {
	out := freeJSON{
		Images: windowJSON{Limit: free.ImagesPerWindow, WindowSeconds: int64(free.ImageWindow.Seconds())},
		Videos: windowJSON{Limit: free.VideosPerWindow, WindowSeconds: int64(free.VideoWindow.Seconds())},
		Former: free.FormerModels(),
	}
	for _, p := range free.Plans() {
		if p.Unmetered && !(words && unmeteredRuns(models, p, now)) {
			continue
		}
		pj := freePlanJSON{
			Offer: p.Offer, Kind: string(p.Kind), MinInputs: p.MinInputs, MaxInputs: p.MaxInputs,
			Settings: p.Settings(), StartFrame: p.StartFrame(), MaxSourceSeconds: p.MaxSourceSeconds,
			Unmetered: p.Unmetered,
		}
		for _, name := range []string{"aspect_ratio", "resolution"} {
			if p.Open(name) {
				pj.Open = append(pj.Open, name)
			}
		}
		out.Plans = append(out.Plans, pj)
	}
	return out
}

// unmeteredRuns reports whether the catalog lists the plan's offer with a
// free variant that takes the plan's run.
func unmeteredRuns(models []catalog.Model, p free.Plan, now time.Time) bool {
	for _, m := range models {
		for _, of := range m.Offers {
			if of.ID == p.Offer {
				_, ok := of.FreeRoute(now, p.MaxInputs, 1)
				return ok
			}
		}
	}
	return false
}

// wordsOpen reports whether framy's account still has free requests today
// (free.Allowance.Words); true without an allowance that says.
func (a *API) wordsOpen() bool {
	if w, ok := a.cfg.Allowance.(interface{ Words() bool }); ok {
		return w.Words()
	}
	return true
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
