// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/agent"
	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/auth"
	"github.com/asterfield-dev/framy/internal/chat"
	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/oauth"
	"github.com/asterfield-dev/framy/internal/providers/openrouter"
	"github.com/asterfield-dev/framy/internal/samples"
	"github.com/asterfield-dev/framy/internal/web"
)

// Stand-ins for what the routes would ask behind them. The test stops every
// request at the gate or just past it, so none of their methods is called.
type (
	nopPeople     struct{ auth.People }
	nopQueue      struct{ api.Queue }
	nopStore      struct{ api.Store }
	nopOAuthStore struct{ oauth.Store }
	nopSaver      struct{ oauth.Saver }
)

// testSite builds the public listener as run does, every optional part on,
// with nothing behind the parts. passed is what the test's own refusal hook
// answers to a request the gate let by, in place of the route; 0 leaves the
// answer to the route.
func testSite(t *testing.T, passed int) *web.Server {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	// A pool that is never asked: it connects on first use only.
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@127.0.0.1:1/nowhere")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	app, err := web.NewApp(web.WithSite("https://framy.test"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewPGSessions(pool, "")
	signIn, err := auth.New(auth.Config{
		ClientID: "1", ClientSecret: "secret", SiteURL: "https://framy.test", BotToken: "1:token",
		Asterfield: config.Asterfield{Issuer: "https://asterfield.test", ClientID: "framy", ClientSecret: "secret"},
		Sessions:   sessions, Accounts: sessions, People: nopPeople{}, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	connector, err := oauth.New(oauth.Config{
		Store: nopOAuthStore{}, Keys: nopSaver{}, Person: signIn.Person, SiteURL: "https://framy.test", Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	jobAPI, err := api.New(api.Config{
		Pool: pool, Queue: nopQueue{}, Store: nopStore{}, Person: signIn.Identify, Log: log,
		Revoke: func(context.Context, int64) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := siteConfig(config.Config{R2: config.R2{Endpoint: "https://abc123.r2.cloudflarestorage.com"}}, app, signIn, log)
	gate := cfg.Refuse
	if gate == nil {
		t.Fatal("the public listener has no gate for a CLI's token")
	}
	// The real gate answers first; what it lets by is answered here, since
	// the routes have nothing behind them in this test.
	cfg.Refuse = func(w http.ResponseWriter, r *http.Request) bool {
		if gate(w, r) {
			return true
		}
		if passed != 0 {
			w.WriteHeader(passed)
		}
		return passed != 0
	}
	// Many requests from one address: the default class must not refuse
	// them before the gate.
	cfg.Limits = web.Limits{web.ClassDefault: web.ClassLimit{}}
	site, err := web.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mountSite(site, siteRoutes{
		app: app, signIn: signIn, health: http.NotFoundHandler(), connect: connector,
		share: func(http.ResponseWriter, *http.Request) {}, api: jobAPI, agent: agent.New(agent.Config{Log: log}),
		samples: &samples.Handler{},
		cli:     web.NewCLI(web.CLIConfig{Dir: t.TempDir(), Version: "v0.1.0", SiteURL: "https://framy.test", Log: log}),
		hooks:   hooksOn, pool: pool, log: log,
	})
	return site
}

// underAgentAPI is whether pattern is a route under agentapi.PathPrefix,
// which CLIRoutes covers as a whole.
func underAgentAPI(pattern string) bool {
	_, path, ok := strings.Cut(pattern, " ")
	if !ok {
		path = pattern
	}
	return strings.HasPrefix(path, agentapi.PathPrefix)
}

var wildcard = regexp.MustCompile(`\{[^}]*\}`)

// requestOf makes a request that reaches pattern's route.
func requestOf(pattern string) *http.Request {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodGet, pattern
	}
	path = wildcard.ReplaceAllStringFunc(strings.ReplaceAll(path, "{$}", ""), func(w string) string {
		if strings.HasSuffix(w, "...}") {
			return "x1/x2"
		}
		return "x1"
	})
	return httptest.NewRequest(method, "https://framy.test"+path, nil)
}

// TestEveryRouteKeepsACLITokenOut sends every route the public listener
// has, through its ServeHTTP, a CLI's token, a site's or a Mini App's token
// and none. A CLI's token is answered 403 not_for_agents on every route
// outside agentapi.CLIRoutes and goes by on those; the other two always go
// by, so the public routes that read no person stay open without a token.
func TestEveryRouteKeepsACLITokenOut(t *testing.T) {
	const passed = 299
	site := testSite(t, passed)
	patterns := site.Patterns()

	// It is every route: the server's own, sign-in's, the API's, and those
	// run adds in cmd/framy.
	for _, want := range []string{
		"/healthz", "GET " + oauth.StartPath, "GET " + oauth.CallbackPath, "POST " + oauth.TicketPath,
		"GET " + chat.SharePath + "{token}", openrouter.HookPattern,
		"GET /auth/asterfield/callback", "POST /auth/asterfield/events",
		"POST /auth/device", "POST /auth/device/token", "GET /api/sessions", "GET /api/me", "GET /assets/", "GET /link",
	} {
		if !slices.Contains(patterns, want) {
			t.Errorf("%q is not among the routes: %q", want, patterns)
		}
	}
	if !slices.ContainsFunc(patterns, func(p string) bool { return strings.HasPrefix(p, "POST /csp") }) {
		t.Errorf("the server's report route is not among the routes: %q", patterns)
	}
	for _, p := range agentapi.CLIRoutes {
		if p != agentapi.PathPrefix && !slices.Contains(patterns, p) {
			t.Errorf("%q of agentapi.CLIRoutes is not a route of the site", p)
		}
	}
	if !slices.ContainsFunc(patterns, underAgentAPI) {
		t.Errorf("no route of the agent API is among the routes: %q", patterns)
	}

	var key [32]byte
	_, _ = rand.Read(key[:])
	cli := agentapi.TokenPrefix + base64.RawURLEncoding.EncodeToString(key[:])
	if len(cli) != agentapi.TokenLen {
		t.Fatalf("a CLI's token of %d characters", len(cli))
	}
	_, _ = rand.Read(key[:])
	other := base64.RawURLEncoding.EncodeToString(key[:])

	refused := 0
	for _, p := range patterns {
		for name, bearer := range map[string]string{"no token": "", "a site's token": other, "a CLI's token": cli} {
			r := requestOf(p)
			if bearer != "" {
				r.Header.Set("Authorization", "Bearer "+bearer)
			}
			w := httptest.NewRecorder()
			site.ServeHTTP(w, r)
			keepOut := bearer == cli && !slices.Contains(agentapi.CLIRoutes, p) && !underAgentAPI(p)
			switch {
			case keepOut && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"error":"`+agentapi.ErrNotForAgents+`"`)):
				t.Errorf("%s with %s: %d %q, want 403 %s", p, name, w.Code, w.Body.String(), agentapi.ErrNotForAgents)
			case keepOut:
				refused++
			case w.Code != passed:
				t.Errorf("%s with %s: %d %q, want it let by", p, name, w.Code, w.Body.String())
			}
		}
	}
	if refused < 20 {
		t.Errorf("a CLI's token was kept out of %d routes of %d", refused, len(patterns))
	}
}

// TestEveryRouteAnswersUnderAnotherHost asks every route of a site whose
// SITE_URL is one name under another one, as after a move the address from
// before is asked by programs, webhooks and open pages: the answer is the
// same, and what it links to is SITE_URL. Only what a browser keeps for one
// host, a cookie, does not go along (docs/releases.md, Moving to
// asterfield.dev).
func TestEveryRouteAnswersUnderAnotherHost(t *testing.T) {
	site := testSite(t, 0)
	// What is made anew for each answer.
	made := regexp.MustCompile(`[A-Za-z0-9_-]{43,}|[0-9T:.-]{19,}Z`)
	visitors := 0
	answer := func(pattern, host string) (out string) {
		defer func() {
			// A route with nothing behind it in this test.
			if e := recover(); e != nil {
				out = fmt.Sprint("panic: ", e)
			}
		}()
		r := requestOf(pattern)
		r.Host = host
		// Each from an address of its own, so that none meets a rate limit.
		visitors++
		r.RemoteAddr = fmt.Sprintf("198.51.100.%d:1000", visitors)
		w := httptest.NewRecorder()
		site.ServeHTTP(w, r)
		return made.ReplaceAllString(fmt.Sprint(w.Code, w.Header(), w.Body.String()), "*")
	}
	for _, p := range site.Patterns() {
		own, other := answer(p, "framy.test"), answer(p, "framy.before.test")
		if own != other {
			t.Errorf("%s answers %.300s under its own name and %.300s under another", p, own, other)
		}
		if strings.Contains(other, "before.test") {
			t.Errorf("%s: an answer names the host it was asked under: %.300s", p, other)
		}
	}
}
