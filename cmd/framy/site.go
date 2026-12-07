// SPDX-License-Identifier: Apache-2.0

package main

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/agent"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/auth"
	"github.com/asterfield-dev/framy/internal/chat"
	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/oauth"
	"github.com/asterfield-dev/framy/internal/samples"
	"github.com/asterfield-dev/framy/internal/web"
)

// siteRoutes are the parts the public listener serves. run builds them from
// the configuration; TestEveryRouteKeepsACLITokenOut builds them with
// nothing behind and goes through every route mountSite registers, so a
// route of the public listener belongs in mountSite and nowhere else.
type siteRoutes struct {
	app    *web.App
	signIn *auth.Auth
	// health is the public /healthz.
	health http.Handler
	// connect is nil when OpenRouter cannot be connected: no SITE_URL, or
	// no KEK to keep the key with.
	connect *oauth.Connector
	// share serves Telegram the files of a result it is sent (#37); nil
	// without the chat flow.
	share http.HandlerFunc
	api   *api.API
	// agent is the agent API under agentapi.PathPrefix (docs/agents.md).
	agent *agent.API
	// cli serves the framy CLI the image carries, for the installers and
	// framy update (docs/agents.md, Install and updates).
	cli *web.CLI
	// samples serves the voice samples (internal/samples); nil without R2.
	samples *samples.Handler
	// OpenRouter's video webhooks (#32), mounted when hooks are on.
	hooks config.Hooks
	pool  *pgxpool.Pool
	queue *jobs.Queue
	log   *slog.Logger
}

// siteConfig is the public listener's web.Config: it adds the security
// headers, the CSRF check, the cache rules, the rate limits and the gate
// that keeps a CLI's token to the routes of docs/agents.md.
func siteConfig(cfg config.Config, app *web.App, signIn *auth.Auth, log *slog.Logger) web.Config {
	return web.Config{
		Log:            log.With("component", "web"),
		R2Endpoint:     cfg.R2.Endpoint,
		CSPExtra:       app.CSP(),
		TrustedProxies: cfg.Web.TrustedProxies,
		Person:         signIn.PersonKey,
		Refuse:         auth.Gate,
	}
}

// mountSite registers every route of the public listener.
func mountSite(site *web.Server, r siteRoutes) {
	r.app.Mount(site)
	r.signIn.Mount(site)
	// Whether framy works: the public /healthz says only that, and the
	// metrics listener gives each part with the version and the commit.
	site.Handle("/healthz", r.health)
	// Connect OpenRouter with OAuth PKCE (#12).
	if r.connect != nil {
		// Both are navigations: over the rate limit the browser goes back
		// to the site, which says to try again in a few minutes.
		busy := web.OnLimit(r.connect.ResultURL(oauth.Unavailable))
		site.HandleFunc("GET "+oauth.StartPath, r.connect.Start, busy)
		// The callback exchanges the code and checks the key, two calls to
		// OpenRouter: more than the server's ten seconds to answer.
		site.HandleFunc("GET "+oauth.CallbackPath, r.connect.Callback, busy, web.Deadlines(10*time.Second, 45*time.Second))
		// The Mini App's ticket for the start in the browser (#489): a fetch
		// of its own script, so over the limit it gets a plain 429.
		site.HandleFunc("POST "+oauth.TicketPath, r.connect.Ticket)
	}
	// Send to Telegram (#37). The wait for a slot and a picture made a JPEG
	// take more than ten seconds to answer.
	if r.share != nil {
		site.HandleFunc("GET "+chat.SharePath+"{token}", r.share, web.Deadlines(10*time.Second, time.Minute))
	}
	// The job API: the catalog and quotes for anyone; uploads, starting a
	// job, reading it, and following it over SSE (#16), for whoever sign-in
	// names.
	r.api.Register(site)
	r.agent.Register(site)
	// The CLI's builds under /cli/, which no token reaches: framy update
	// asks for them anonymously.
	r.cli.Mount(site)
	// The voice samples, public data: they read no person.
	if r.samples != nil {
		r.samples.Register(site)
	}
	mountOpenRouterHook(site, r.hooks, r.pool, r.queue, r.log)
	mountFalHook(site, r.hooks, r.pool, r.queue, r.log)
}
