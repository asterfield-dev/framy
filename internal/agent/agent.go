// SPDX-License-Identifier: Apache-2.0

// Package agent serves framy's agent API (docs/agents.md) under
// agentapi.PathPrefix: the meta, the vocabulary of fields, the model list
// and the model cards. The wire types are internal/agentapi's; the mapping
// of fields to an offer's own parameters is internal/catalog's (fields.go),
// beside the composer's defaults it follows, so the quote and the runs of
// #68 map a run the same way the card describes it.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/metrics"
	"github.com/asterfield-dev/framy/internal/web"
)

// MinCLI is the oldest CLI the server serves: the first release with the
// CLI. A change an older CLI would misread raises it. Meta writes it and
// the server's version alike, without the tag's v, and the CLI compares
// them as semantic versions.
const MinCLI = "0.1.0-alpha.12"

// DefaultCatalogTTL is how often the catalog is read again from the
// database; the sync changes it once an hour.
const DefaultCatalogTTL = time.Minute

// Store is what the agent API reads of the database: *db.Store.
type Store interface {
	// Catalog is every model that is on and shown, with its offers that are,
	// and CatalogSyncedAt when the last sync saved it.
	Catalog(ctx context.Context) ([]catalog.Model, error)
	CatalogSyncedAt(ctx context.Context) (time.Time, error)
	// TypicalSeconds is how long a run of each offer typically takes.
	TypicalSeconds(ctx context.Context) (map[string]int, error)
}

// Connections are the person's provider keys: *keys.Service. A nil
// *keys.Service answers keys.ErrDisabled, which is no connection.
type Connections interface {
	List(ctx context.Context, userID int64) ([]keys.Connection, error)
}

// Allowance reads the person's free meters: *free.Allowance.
type Allowance interface {
	Usage(ctx context.Context, userID int64) (free.Usage, error)
}

// Config is the agent API's setup.
type Config struct {
	Store Store
	// Vocabulary is catalog/fields.yaml (catalog.Files.Vocabulary).
	Vocabulary catalog.Vocabulary
	// Person names the signed-in person behind a request, as the site's API
	// has it. Nil, and a lookup that fails, is nobody: every route here
	// answers anyone.
	Person func(*http.Request) (userID int64, ok bool, err error)
	// Keys is nil without a KEK file, which is no connection for anyone.
	Keys Connections
	// Allowance is nil in tests that leave the free allowance out: no free
	// slot then makes a model payable.
	Allowance Allowance
	// Jobs is the site's job path (*api.API), which quotes and runs go
	// through. Nil answers them 503 unavailable.
	Jobs Jobs
	// SiteURL is where the site is, for a run's page; a run's URL is a path
	// without it.
	SiteURL string
	// Version is the server's version, which Meta reports.
	Version string
	Log     *slog.Logger
	Now     func() time.Time
	// CatalogTTL is DefaultCatalogTTL when zero.
	CatalogTTL time.Duration
	// Ping is how long GET events stays quiet before a ": ping" comment;
	// DefaultPing when zero.
	Ping time.Duration
	// Left tells what a person's key may still spend, as its provider
	// tells the key itself; nil leaves left_usd out of GET status.
	Left KeyLeft
	// LeftTTL is how long GET status keeps what Left told of a key;
	// DefaultLeftTTL when zero.
	LeftTTL time.Duration
}

// KeyLeft tells what a person's key at provider may still spend before the
// provider refuses it: OpenRouter's GET /key, read with the key itself.
// ok is false when nothing bounds the key, or the provider tells nobody.
type KeyLeft interface {
	Left(ctx context.Context, user int64, provider string) (usd float64, ok bool, err error)
}

// DefaultPing is the heartbeat of GET events (docs/agents.md, Runs).
const DefaultPing = 30 * time.Second

// DefaultLeftTTL is how long GET status keeps what a key may still spend.
const DefaultLeftTTL = time.Minute

// API serves the routes.
type API struct {
	cfg    Config
	log    *slog.Logger
	fields agentapi.Fields
	cache  cache
	left   leftCache
}

// New makes the agent API.
func New(cfg Config) *API {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.CatalogTTL <= 0 {
		cfg.CatalogTTL = DefaultCatalogTTL
	}
	if cfg.Ping <= 0 {
		cfg.Ping = DefaultPing
	}
	if cfg.LeftTTL <= 0 {
		cfg.LeftTTL = DefaultLeftTTL
	}
	return &API{cfg: cfg, log: cfg.Log, fields: fieldsOf(cfg.Vocabulary), cache: cache{ttl: cfg.CatalogTTL}}
}

// Register puts the routes on the public server. A model's id has a slash,
// so the card's pattern takes the rest of the path.
func (a *API) Register(site *web.Server) {
	p := agentapi.PathPrefix
	site.HandleFunc("GET "+p+"meta", a.counted("meta", a.meta))
	site.HandleFunc("GET "+p+"fields", a.counted("fields", a.fieldsRoute))
	site.HandleFunc("GET "+p+"models", a.counted("models", a.models))
	site.HandleFunc("GET "+p+"models/{id...}", a.counted("model", a.card))
	site.HandleFunc("POST "+p+"quote", a.counted("quote", a.quote))
	site.HandleFunc("POST "+p+"runs", a.counted("start", a.startRun), web.Limit(web.ClassJob))
	site.HandleFunc("GET "+p+"runs/{id}", a.counted("run", a.getRun))
	site.HandleFunc("GET "+p+"runs", a.counted("runs_list", a.listRuns))
	site.HandleFunc("POST "+p+"runs/{id}/cancel", a.counted("cancel", a.cancelRun))
	site.HandleFunc("GET "+p+"events", a.counted("events", a.events), web.Stream())
	site.HandleFunc("GET "+p+"status", a.counted("status", a.status))
}

func (a *API) counted(route string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		metrics.AgentRequests.Inc(route)
		h(w, r)
	}
}

func (a *API) meta(w http.ResponseWriter, r *http.Request) {
	c, err := a.cache.get(r.Context(), a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := agentapi.Meta{API: agentapi.Version, Server: strings.TrimPrefix(a.cfg.Version, "v"), MinCLI: MinCLI}
	if !c.synced.IsZero() {
		at := c.synced.UTC()
		out.CatalogSyncedAt = &at
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) fieldsRoute(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.fields)
}

// fieldsOf is GET fields: the vocabulary as catalog/fields.yaml has it.
func fieldsOf(v catalog.Vocabulary) agentapi.Fields {
	out := agentapi.Fields{Fields: []agentapi.FieldDef{}, Roles: []agentapi.RoleDef{}}
	for _, f := range v.Fields {
		d := agentapi.FieldDef{Name: f.Name, Flag: f.Flag, Type: f.Type, Meaning: f.Meaning, Unit: f.Unit, Min: f.Min, Max: f.Max}
		for _, k := range f.Kinds {
			d.Kinds = append(d.Kinds, string(k))
		}
		for _, x := range f.Values {
			d.Values = append(d.Values, x)
		}
		out.Fields = append(out.Fields, d)
	}
	for _, r := range v.Roles {
		out.Roles = append(out.Roles, agentapi.RoleDef{Name: r.Name, Flag: r.Flag, Media: r.Media, Meaning: r.Meaning})
	}
	return out
}

// person is the signed-in person of a request, 0 for nobody. A lookup that
// failed is answered as for nobody: these routes answer anyone.
func (a *API) person(r *http.Request) int64 {
	if a.cfg.Person == nil {
		return 0
	}
	id, ok, err := a.cfg.Person(r)
	if err != nil {
		a.log.Warn("look up the person of a request", "path", r.URL.Path, "error", err)
		return 0
	}
	if !ok {
		return 0
	}
	return id
}

// payer is what of the person decides what they can pay with: their
// connections and their free meters.
type payer struct {
	signedIn bool
	conns    map[string]keys.Connection
	usage    *free.Usage
}

// allows reports whether the person can see and run offers of provider and
// kind: ElevenLabs image and video offers require an ElevenLabs key with Pro+
// Image & Video access (keys.AllowsProvider).
func (p payer) allows(provider string, kind catalog.Kind) bool {
	if !catalog.NeedsImageVideo(provider, kind) {
		return true
	}
	if len(p.conns) == 0 {
		return false
	}
	conns := make([]keys.Connection, 0, len(p.conns))
	for _, c := range p.conns {
		conns = append(conns, c)
	}
	return keys.AllowsProvider(conns, provider, kind)
}

// has reports whether the person has a connection of the provider.
func (p payer) has(provider string) bool {
	_, ok := p.conns[provider]
	return ok
}

// needsPlan is the refusal of a run on an ElevenLabs image or video offer the
// person's key does not open: no_connection when they have no ElevenLabs key,
// paid_plan_required when they have one without Image & Video access.
func (p payer) needsPlan() *refusal {
	if !p.has(catalog.ElevenLabs) {
		return newRefusal(http.StatusPaymentRequired, agentapi.ErrNoConnection,
			"connect an ElevenLabs key (Pro plan or above with Image & Video access) first")
	}
	return newRefusal(http.StatusForbidden, agentapi.ErrPaidPlanRequired,
		"ElevenLabs Image & Video requires a Pro plan or above with Image & Video permission on your key; upgrade and press Check in settings")
}

// payerOf reads the person's connections and meters, for nobody none.
func (a *API) payerOf(ctx context.Context, userID int64) (payer, error) {
	p := payer{signedIn: userID != 0, conns: map[string]keys.Connection{}}
	if userID == 0 {
		return p, nil
	}
	if a.cfg.Keys != nil {
		conns, err := a.cfg.Keys.List(ctx, userID)
		switch {
		case errors.Is(err, keys.ErrDisabled):
		case err != nil:
			return payer{}, err
		}
		for _, c := range conns {
			p.conns[c.Provider] = c
		}
	}
	if a.cfg.Allowance != nil {
		u, err := a.cfg.Allowance.Usage(ctx, userID)
		if err != nil {
			return payer{}, err
		}
		p.usage = &u
	}
	return p, nil
}

func (a *API) models(w http.ResponseWriter, r *http.Request) {
	f, bad := parseFilter(r, a.cfg.Vocabulary)
	if bad != nil {
		writeJSON(w, http.StatusBadRequest, bad)
		return
	}
	ctx := r.Context()
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	p, err := a.payerOf(ctx, a.person(r))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list(c, p, f))
}

func (a *API) card(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	id := r.PathValue("id")
	raw := c.lookup(id)
	if raw == nil {
		writeJSON(w, http.StatusNotFound, &agentapi.Error{Code: agentapi.ErrUnknownModel,
			Message: "no model has the id or short id " + id + "; framy models lists them"})
		return
	}
	p, err := a.payerOf(ctx, a.person(r))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	vw := raw.forPayer(p)
	if vw == nil {
		writeJSON(w, http.StatusNotFound, &agentapi.Error{Code: agentapi.ErrUnknownModel,
			Message: raw.m.ID + " requires an ElevenLabs Pro plan or above with Image & Video permission on your key"})
		return
	}
	writeJSON(w, http.StatusOK, vw.cardFor(p, c.typical))
}

func (a *API) internal(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("agent api", "method", r.Method, "path", r.URL.Path, "error", err)
	writeJSON(w, http.StatusInternalServerError, &agentapi.Error{Code: codeInternal, Message: "something went wrong; try again"})
}

// codeInternal is the site's code of a failure of framy's own.
const codeInternal = "internal"

// cache keeps the catalog and its cards between reads of the database. The
// cards are made again only when the sync saved a new catalog.
type cache struct {
	ttl time.Duration

	mu      sync.Mutex
	current *catalogView
	readAt  time.Time
}

// catalogView is the catalog as the agent API describes it: a view of every
// shown model, made once per sync.
type catalogView struct {
	synced time.Time
	// models are the catalog's, for the fast mode of a model.
	models  []catalog.Model
	views   []*view
	byID    map[string]*view
	byShort map[string]*view
	typical map[string]int
}

func (c *cache) get(ctx context.Context, store Store, v catalog.Vocabulary, now time.Time) (*catalogView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil && now.Sub(c.readAt) < c.ttl {
		return c.current, nil
	}
	synced, err := store.CatalogSyncedAt(ctx)
	if err != nil {
		return nil, err
	}
	typical, err := store.TypicalSeconds(ctx)
	if err != nil {
		return nil, err
	}
	if c.current != nil && c.current.synced.Equal(synced) {
		next := *c.current
		next.typical = typical
		c.current, c.readAt = &next, now
		return c.current, nil
	}
	models, err := store.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	cv := build(models, v)
	cv.synced, cv.typical = synced, typical
	c.current, c.readAt = cv, now
	return cv, nil
}

// lookup finds a model by its id or its short id.
func (c *catalogView) lookup(id string) *view {
	if vw, ok := c.byID[id]; ok {
		return vw
	}
	return c.byShort[id]
}
