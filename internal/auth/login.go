// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// loginCookie holds what the callback needs to recognise the browser that
// started a sign-in: the state, the nonce, the PKCE verifier and where to go
// afterwards. A sign-in lives ten minutes, and its callback takes it out of
// the cookie whatever the outcome. A table would need a write for every
// visitor of /auth/login, signed in or not, and a sweep; the cookie needs
// neither, and what it holds is of use only to the browser it was set on.
//
// It holds the last maxPending sign-ins of the browser, not one: two tabs,
// or Sign in pressed again while Telegram's page was slow, each finish on
// their own, where a single one would make the earlier callback fail on the
// state and the later one find nothing.
//
// The cookie is signed (sealLogin), so a browser can carry it but not write
// it. Unsigned, the callback's checks of the state and the nonce would compare
// what came back from Telegram with values the client chose: someone holding
// another person's code and the state and nonce of their sign-in (a callback
// address in a history or a proxy's log) could write a cookie to match and
// be signed in as them, with only Telegram's check of the PKCE verifier in
// the way.
const (
	loginCookie = "__Host-framy_login"
	loginLife   = 10 * time.Minute
	// loginKeyInfo names what the key derived from the client secret is
	// for, so it is used for nothing else.
	loginKeyInfo = "framy sign-in cookie"
	// deviceKeyInfo names the key of the codes of a device sign-in.
	deviceKeyInfo = "framy device codes"
	// maxPending is how many sign-ins a browser keeps open at once; a
	// newer one pushes the oldest out.
	maxPending = 3
	// maxLoginCookie bounds the cookie's value below the 4096 bytes a
	// browser keeps of a cookie: the oldest sign-ins go first when long
	// return_to paths would pass it.
	maxLoginCookie = 3600
)

// telegramScopes of the sign-in: `profile` gives the `id` claim, which is the
// account, and `telegram:bot_access` lets the bot write to the person's DM,
// so a result made on the site can arrive in Telegram.
var telegramScopes = []string{oidc.ScopeOpenID, "profile", "telegram:bot_access"}

type loginState struct {
	// Way is the upstream the sign-in was started at, "" for Telegram: a
	// callback finishes only a sign-in of its own, so an answer of one
	// provider is never taken for the other's.
	Way      string `json:"p,omitempty"`
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	ReturnTo string `json:"r,omitempty"`
	// Silent: the page began it by itself (silent.go), and nothing is said
	// of how it ends.
	Silent bool  `json:"q,omitempty"`
	At     int64 `json:"t"`
}

// upstream is an OpenID Connect provider the site signs people in with:
// Telegram Login, or the Asterfield account (asterfield.go).
type upstream struct {
	// name is what loginState calls it; result starts its results in the
	// metrics and the log.
	name, result                                string
	issuer, clientID, clientSecret, redirectURL string
	scopes                                      []string
	http                                        *http.Client
	now                                         func() time.Time
	// places holds one for each code being traded now, and wait is how long
	// a sign-in waits for one (tradePlaces).
	places chan struct{}
	wait   time.Duration
	// recheck: a sign-in is not sent to a provider last heard of longer ago
	// than this without asking it again (reach). Zero asks once for good.
	recheck time.Duration

	// prov is read without mu, and stored by who holds it or by askHealth,
	// the first time.
	prov atomic.Pointer[provider]
	mu   sync.Mutex
	// heard is when prov was read; failed and err are the last try that
	// did not get an answer.
	heard, failed time.Time
	err           error

	health health
}

// provider is what a sign-in reads from the discovery document.
type provider struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	// endSession is where a browser signs out of the provider, "" when it
	// names no such page of its own.
	endSession string
}

// provider reads the discovery document once, on the first sign-in, and
// keeps the result. A failure is not kept: the next attempt asks again.
// Starting without the network is not an error of this package's.
func (u *upstream) provider(ctx context.Context) (*provider, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if p := u.prov.Load(); p != nil {
		return p, nil
	}
	return u.discover(ctx)
}

// tradePlaces is how many codes are traded at a provider side by side, and
// tradeWait how long a sign-in waits for its turn. One takes some tens of
// milliseconds, so this is hundreds a second; a wait that long means that the
// provider hardly answers, and the page then says so within the server's ten
// seconds for an answer.
//
// There is no limit on how many are traded in a time: with one, ninety
// networks with made-up codes, each within its own web.ClassAuth, shut the
// sign-in for everybody.
const (
	tradePlaces = 32
	tradeWait   = 3 * time.Second
)

// trade waits until a code may be traded. done gives the place back.
func (u *upstream) trade(ctx context.Context) (done func(), ok bool) {
	ctx, cancel := context.WithTimeout(ctx, u.wait)
	defer cancel()
	select {
	case u.places <- struct{}{}:
		return func() { <-u.places }, true
	case <-ctx.Done():
		return nil, false
	}
}

const (
	// reachTimeout bounds the question whether a provider answers, which a
	// person waits for after pressing Sign in.
	reachTimeout = 5 * time.Second
	// failedFor is how long one failure answers for the sign-ins that were
	// waiting behind it, so they do not each wait reachTimeout in turn.
	failedFor = 3 * time.Second
)

// reach is provider for a browser about to be sent there: with recheck set
// it makes sure the provider answers now. A provider that is down would
// show the person its tunnel's error page, in English and with no way back;
// framy says it in their language instead.
func (u *upstream) reach(ctx context.Context) (*provider, error) {
	if u.recheck == 0 {
		return u.provider(ctx)
	}
	return u.ask(ctx, u.recheck)
}

// ask is the provider when it answered less than within ago, and else its
// answer now.
func (u *upstream) ask(ctx context.Context, within time.Duration) (*provider, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	switch p := u.prov.Load(); {
	case p != nil && now.Sub(u.heard) < within:
		return p, nil
	case u.err != nil && now.Sub(u.failed) < failedFor:
		return nil, u.err
	}
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	p, err := u.discover(ctx)
	if err != nil && context.Cause(ctx) != context.Canceled {
		u.failed, u.err = u.now(), err
	}
	return p, err
}

// discover asks the provider and keeps its answer. u.mu is held.
func (u *upstream) discover(ctx context.Context) (*provider, error) {
	p, err := u.read(ctx)
	if err != nil {
		return nil, err
	}
	u.prov.Store(p)
	u.heard, u.err = u.now(), nil
	return p, nil
}

// read asks the provider for its discovery document.
func (u *upstream) read(ctx context.Context) (*provider, error) {
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, u.http), u.issuer)
	if err != nil {
		return nil, fmt.Errorf("discover %s: %w", u.issuer, err)
	}
	var more struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := p.Claims(&more); err != nil || !strings.HasPrefix(more.EndSession, u.issuer+"/") {
		more.EndSession = ""
	}
	ep := p.Endpoint()
	// Said outright: auto-detection would try the body first and, on a
	// refusal, the header, which is a second request carrying the secret.
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return &provider{
		endSession: more.EndSession,
		oauth: &oauth2.Config{
			ClientID:     u.clientID,
			ClientSecret: u.clientSecret,
			Endpoint:     ep,
			RedirectURL:  u.redirectURL,
			Scopes:       u.scopes,
		},
		// Telegram's discovery document also lists ES256K, which this
		// verifier would not take anyway; the list is cut to what both
		// providers sign with. The context only carries the HTTP client for
		// the key set.
		verifier: p.VerifierContext(oidc.ClientContext(context.Background(), keysClient(u.http, u.now)), &oidc.Config{
			ClientID:             u.clientID,
			SupportedSigningAlgs: []string{oidc.RS256},
			Now:                  u.now,
		}),
	}, nil
}

// way is where Sign in leads: the Asterfield account when there is one,
// else Telegram.
func (a *Auth) way() *upstream {
	if a.account != nil {
		return a.account
	}
	return a.telegram
}

// Login starts the sign-in: it makes a state, a nonce and a PKCE verifier,
// keeps them in a short-lived cookie and redirects to Telegram, or to the
// Asterfield account when it is configured. `return_to`
// is where the person lands afterwards; only a path on this site is believed.
// When sign-in cannot start, it sends the browser to `/?sign_in=unavailable`.
// With `silent=1`, which the page asks for and no person, the account shows
// no page (`prompt=none`), and a browser that is not to go stays at
// `return_to` (silent.go).
func (a *Auth) Login() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to, silent := safeReturnTo(r.URL.Query().Get("return_to")), isSilent(r)
		if silent {
			if why := a.staysHome(r); why != "" {
				stay(w, why, to)
				return
			}
		}
		if !a.SiteEnabled() {
			signInUnavailable(w)
			return
		}
		up := a.way()
		var p *provider
		if silent {
			if p = up.alive(r.Context()); p == nil {
				stay(w, "down", to)
				return
			}
		} else {
			var err error
			if p, err = up.reach(r.Context()); err != nil {
				a.log.Warn("sign-in provider unavailable", "error", err)
				metrics.AuthResults.Inc(up.result + "_unavailable")
				signInUnavailable(w)
				return
			}
		}
		state, err1 := randomString()
		nonce, err2 := randomString()
		if err := errors.Join(err1, err2); err != nil {
			a.log.Error("random for sign-in", "error", err)
			signInUnavailable(w)
			return
		}
		st := loginState{
			Way:      up.name,
			State:    state,
			Nonce:    nonce,
			Verifier: oauth2.GenerateVerifier(),
			ReturnTo: to,
			Silent:   silent,
			At:       a.now().Unix(),
		}
		pending, _ := a.readLogins(r)
		a.setLogins(w, append(a.live(pending), st))
		opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier), oidc.Nonce(st.Nonce)}
		switch {
		case silent:
			opts = append(opts, oauth2.SetAuthURLParam("prompt", "none"))
		case up == a.account && left(r):
			opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"))
		}
		redirect(w, p.oauth.AuthCodeURL(st.State, opts...))
	})
}

// failure is a refused sign-in: reason is what the person's browser is told,
// result is the metric and the log line, after the upstream's own prefix.
type failure struct {
	reason, result string
	err            error
}

// Callback is Telegram's redirect back. It finds its sign-in in the cookie
// by the state, trades the code (with the PKCE verifier, the client
// authenticated in a header) for tokens, verifies the id_token and its
// nonce, takes the account from the `id` claim, records the person in core
// and starts a session in place of the browser's earlier one. A failure
// redirects to `/?sign_in=<reason>` with reason one of `cancelled`,
// `expired`, `failed` and `unavailable`, and sets no session. One the page
// began by itself goes back to where it was and says nothing.
//
// It stays beside the account's callback (AsterfieldCallback): a sign-in
// started at Telegram before the account was turned on ends here.
func (a *Auth) Callback() http.Handler { return a.callback(a.telegram) }

// signedIn is who a sign-in was for.
type signedIn struct {
	user int64
	// began is when the proof of it was signed (Session.Began).
	began time.Time
	// sub is the person's number in the Asterfield account, sid the session
	// of the account and idToken its token, "" for a sign-in with Telegram.
	sub, sid, idToken string
	// other: the account's last sign-in here was for another Telegram
	// number, so framy opens as another person than the last time.
	other bool
}

func (a *Auth) callback(up *upstream) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.SiteEnabled() {
			signInUnavailable(w)
			return
		}
		q := r.URL.Query()
		pending, found := a.readLogins(r)
		// The sign-in this callback answers is used once, whatever happens;
		// the browser's others stay for their own callbacks. Taking it out of
		// the cookie is not enough: the cookie is the client's to send again.
		st, matched, rest := takeLogin(pending, up.name, q.Get("state"))
		rest = a.live(rest)
		again := matched && !a.spend(st)
		a.setLogins(w, rest)
		var (
			who signedIn
			f   *failure
		)
		switch {
		case found == loginForged:
			f = &failure{reason: "expired", result: "cookie", err: errors.New("the login cookie is not signed by this server")}
		case q.Get("error") != "" && (matched || len(rest) > 0):
			// An answer with an error grants nothing, so it is told as it
			// is, whichever of the browser's sign-ins it ends.
			f = up.answered(q.Get("error"))
		case again || matched && !a.fresh(st):
			f = &failure{reason: "expired", result: "no_state"}
		case matched:
			who, f = a.finishLogin(r, up, st)
		case len(rest) == 0:
			f = &failure{reason: "expired", result: "no_state"}
		default:
			f = &failure{reason: "failed", result: "state", err: errors.New("state does not match")}
		}
		if f != nil {
			a.refuse(w, r, up, st, f)
			return
		}
		expires := a.now().Add(SessionLife)
		secret, _, err := a.newSession(r, who, KindSite, expires)
		if errors.Is(err, ErrSignedOut) {
			// The event came after the account was written down.
			a.refuse(w, r, up, st, signedOutSince())
			return
		}
		if err != nil {
			a.log.Error("start a session", "error", err)
			if st.Silent {
				stay(w, "error", safeReturnTo(st.ReturnTo))
				return
			}
			metrics.AuthResults.Inc(up.result + "_error")
			redirect(w, "/?sign_in=failed")
			return
		}
		a.endReplaced(r)
		a.setSessionCookie(w, secret, expires)
		metrics.AuthResults.Inc(up.result + "_ok")
		to := safeReturnTo(st.ReturnTo)
		if up == a.account {
			clearCookie(w, leftCookie)
			if a.signedIn != nil {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
				go func() {
					defer cancel()
					a.signedIn(ctx, who.user)
				}()
			}
			if who.other {
				to = otherPerson(to)
			}
		}
		redirect(w, to)
	})
}

// refuse counts and logs the refused sign-in st, the zero one when it is not
// known which it was, and tells the person's browser.
func (a *Auth) refuse(w http.ResponseWriter, r *http.Request, up *upstream, st loginState, f *failure) {
	if st.Silent {
		// That nobody is signed in at the account, or did not say yes to
		// framy there, is an answer as good as any.
		a.log.Info("a silent sign-in let nobody in", "result", f.result, "error", f.err)
		stay(w, f.result, safeReturnTo(st.ReturnTo))
		return
	}
	metrics.AuthResults.Inc(up.result + "_" + f.result)
	level := slog.LevelWarn
	if f.result == "no_state" || f.result == "denied" || f.result == "signed_out" {
		level = slog.LevelInfo
	}
	a.log.Log(r.Context(), level, "sign-in refused", "result", up.result+"_"+f.result, "error", f.err)
	redirect(w, "/?sign_in="+f.reason)
}

// spend takes a sign-in whose callback came, and reports whether it was the
// first. The sign-in is remembered in this process for as long as its cookie
// is good; a restart meanwhile lets it come back once more, to a code the
// provider has taken already.
func (a *Auth) spend(st loginState) bool {
	now := a.now()
	a.spentMu.Lock()
	defer a.spentMu.Unlock()
	if _, ok := a.spent[st.State]; ok {
		return false
	}
	if len(a.spent) >= maxCached {
		for state, until := range a.spent {
			if now.After(until) {
				delete(a.spent, state)
			}
		}
		if len(a.spent) >= maxCached {
			clear(a.spent)
		}
	}
	a.spent[st.State] = time.Unix(st.At, 0).Add(loginLife + time.Minute)
	return true
}

// endReplaced ends the session of the cookie a new sign-in is about to
// replace: signing in again, or as someone else, leaves no older session
// open behind the browser's back, and a copy of the old cookie that got out
// stops working. A failure is only logged; the old session then ends when
// its time is up.
func (a *Auth) endReplaced(r *http.Request) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return
	}
	h, ok := hashToken(c.Value)
	if !ok {
		return
	}
	a.forget(h)
	if err := a.sessions.Delete(r.Context(), h); err != nil {
		a.log.Warn("end the session a sign-in replaced", "error", err)
	}
}

// answered is an answer of the provider's that carries an error.
func (u *upstream) answered(e string) *failure {
	switch {
	case e == "access_denied":
		return &failure{reason: "cancelled", result: "denied"}
	case u.name == asterfieldWay && (e == "temporarily_unavailable" || e == "server_error"):
		return &failure{reason: "unavailable", result: "unavailable", err: fmt.Errorf("the provider answered error=%q", e)}
	}
	return &failure{reason: "failed", result: "provider", err: fmt.Errorf("the provider answered error=%q", e)}
}

// finishLogin is the callback after its sign-in was found in the cookie by
// the state: every other check the design lists, in the order that spends
// the least before refusing.
func (a *Auth) finishLogin(r *http.Request, up *upstream, st loginState) (signedIn, *failure) {
	q := r.URL.Query()
	if up == a.account && q.Get("iss") != up.issuer {
		// RFC 9207: the answer says who gives it, so a code of one provider
		// is not taken to the other.
		return signedIn{}, &failure{reason: "failed", result: "issuer", err: errors.New("the answer is not the account's")}
	}
	code := q.Get("code")
	if code == "" {
		return signedIn{}, &failure{reason: "failed", result: "state", err: errors.New("no code")}
	}
	p, err := up.provider(r.Context())
	if err != nil {
		return signedIn{}, &failure{reason: "unavailable", result: "unavailable", err: err}
	}
	done, ok := up.trade(r.Context())
	if !ok {
		return signedIn{}, &failure{reason: "unavailable", result: "busy", err: errors.New("too many sign-ins at once")}
	}
	ctx := oidc.ClientContext(r.Context(), up.http)
	tok, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	done()
	if err != nil {
		// An oauth2.RetrieveError carries the provider's body; its error
		// code is all that is kept.
		var re *oauth2.RetrieveError
		refused := errors.As(err, &re)
		if refused {
			err = fmt.Errorf("the token endpoint refused the code: %s %s", re.Response.Status, re.ErrorCode)
		}
		if up.name == asterfieldWay && (!refused || re.Response.StatusCode >= 500 || re.Response.StatusCode == http.StatusTooManyRequests) {
			// The account went down while the person was on their way back,
			// or has too much to do: the same press again is no help for a
			// few minutes.
			return signedIn{}, &failure{reason: "unavailable", result: "unavailable", err: err}
		}
		return signedIn{}, &failure{reason: "failed", result: "exchange", err: err}
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return signedIn{}, &failure{reason: "failed", result: "token", err: errors.New("no id_token in the token response")}
	}
	idToken, err := p.verifier.Verify(ctx, rawID)
	if err != nil {
		return signedIn{}, &failure{reason: "failed", result: "token", err: err}
	}
	// Verify does not check the nonce; this does.
	if st.Nonce == "" || !equal(idToken.Nonce, st.Nonce) {
		return signedIn{}, &failure{reason: "failed", result: "nonce", err: errors.New("nonce does not match")}
	}
	if up == a.account {
		return a.asterfieldPerson(r.Context(), idToken, rawID)
	}
	return a.telegramPerson(r.Context(), idToken)
}

// telegramPerson takes the person from Telegram's id_token, records them in
// core and keeps their name and photo for the site.
func (a *Auth) telegramPerson(ctx context.Context, idToken *oidc.IDToken) (signedIn, *failure) {
	var c claims
	if err := idToken.Claims(&c); err != nil {
		return signedIn{}, &failure{reason: "failed", result: "claims", err: err}
	}
	user, err := c.user()
	if err != nil {
		return signedIn{}, &failure{reason: "failed", result: "claims", err: err}
	}
	if err := a.people.Touch(ctx, user, nil); err != nil {
		return signedIn{}, &failure{reason: "failed", result: "error", err: fmt.Errorf("record the person in core: %w", err)}
	}
	a.setCard(ctx, user.ID, c.displayName(), c.Picture)
	return signedIn{user: user.ID, began: idToken.IssuedAt}, nil
}

// claims are the parts of Telegram's id_token this package reads. `sub` is
// not among them: the account is `id`, the Telegram user id the bot and the
// Mini App use, and `sub` is not that number.
type claims struct {
	ID                json.RawMessage `json:"id"`
	Name              string          `json:"name"`
	GivenName         string          `json:"given_name"`
	FamilyName        string          `json:"family_name"`
	PreferredUsername string          `json:"preferred_username"`
	Locale            string          `json:"locale"`
	Picture           string          `json:"picture"`
}

// displayName is the name the site shows: the whole name as Telegram wrote
// it, else its parts, else the username.
func (c claims) displayName() string {
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	if n := strings.TrimSpace(c.GivenName + " " + c.FamilyName); n != "" {
		return n
	}
	return c.PreferredUsername
}

// user builds the tg.User that core.touch takes. `id` is a number in
// Telegram's tokens; a string of digits is read as well, and anything else
// (a fraction, zero, a negative, nothing) is no account.
func (c claims) user() (tg.User, error) {
	id, ok := telegramID(c.ID)
	if !ok {
		return tg.User{}, errors.New("the id_token has no usable id claim")
	}
	u := tg.User{ID: id, Username: c.PreferredUsername, LanguageCode: language(c.Locale)}
	switch {
	case c.GivenName != "" || c.FamilyName != "":
		u.FirstName, u.LastName = c.GivenName, c.FamilyName
	case c.Name != "" && !strings.ContainsAny(c.Name, " \t\n"):
		// A name of one word is a first name. A longer one cannot be told
		// from "Mary Ann" and "Smith" apart, and a wrong split would
		// overwrite what the bot wrote to the shared core.person; it is left
		// out, and the bot fills the names in at the person's next message.
		u.FirstName = c.Name
	}
	return u, nil
}

// telegramID reads a Telegram user id of a token's claim.
func telegramID(raw json.RawMessage) (int64, bool) {
	text := strings.TrimSpace(string(raw))
	if s, err := strconv.Unquote(text); err == nil {
		text = s
	}
	id, err := strconv.ParseInt(text, 10, 64)
	return id, err == nil && id > 0
}

// language reduces a locale such as "en-US" or "ru_RU" to the two or three
// letters core.touch takes, or "" for anything else.
func language(locale string) string {
	l, _, _ := strings.Cut(strings.ReplaceAll(locale, "_", "-"), "-")
	l = strings.ToLower(l)
	if len(l) < 2 || len(l) > 3 {
		return ""
	}
	for _, r := range l {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return l
}

// What readLogins found.
type loginFind int

const (
	loginNone   loginFind = iota // no cookie, or one too old
	loginForged                  // a cookie this server did not sign
	loginFound
)

// sealLogin is the value of the login cookie: the JSON of the sign-ins as
// base64url, a dot, and the HMAC-SHA256 of that text under the login key.
func (a *Auth) sealLogin(pending []loginState) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(pending)
	payload := base64.RawURLEncoding.EncodeToString(bytes.TrimSpace(buf.Bytes()))
	return payload + "." + base64.RawURLEncoding.EncodeToString(a.loginMAC(payload))
}

func (a *Auth) loginMAC(payload string) []byte {
	m := hmac.New(sha256.New, a.loginKey)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// readLogins reads the sign-ins of the login cookie, old ones included.
// Nothing in it is believed before its signature matches: a cookie that is
// damaged or signed by anyone else (a key since rotated with the client
// secret included) is forged, and gives none.
func (a *Auth) readLogins(r *http.Request) ([]loginState, loginFind) {
	c, err := r.Cookie(loginCookie)
	if err != nil {
		return nil, loginNone
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if !ok || err != nil || !hmac.Equal(mac, a.loginMAC(payload)) {
		return nil, loginForged
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	var pending []loginState
	if err != nil || json.Unmarshal(raw, &pending) != nil {
		return nil, loginForged
	}
	for _, st := range pending {
		if st.State == "" || st.Verifier == "" {
			return nil, loginForged
		}
	}
	return pending, loginFound
}

// fresh reports whether a sign-in is younger than loginLife.
func (a *Auth) fresh(st loginState) bool {
	age := a.now().Sub(time.Unix(st.At, 0))
	return age <= loginLife && age >= -time.Minute
}

// live is the sign-ins still fresh.
func (a *Auth) live(pending []loginState) []loginState {
	out := pending[:0:0]
	for _, st := range pending {
		if a.fresh(st) {
			out = append(out, st)
		}
	}
	return out
}

// takeLogin finds the sign-in of the state that was started at way and
// returns it apart from the others.
func takeLogin(pending []loginState, way, state string) (st loginState, ok bool, rest []loginState) {
	for _, p := range pending {
		if !ok && state != "" && p.Way == way && equal(p.State, state) {
			st, ok = p, true
			continue
		}
		rest = append(rest, p)
	}
	return st, ok, rest
}

// setLogins writes the browser's open sign-ins, the newest maxPending that
// fit, or clears the cookie when there are none. It lives as long as the
// newest of them.
func (a *Auth) setLogins(w http.ResponseWriter, pending []loginState) {
	if len(pending) > maxPending {
		pending = pending[len(pending)-maxPending:]
	}
	value := a.sealLogin(pending)
	for len(value) > maxLoginCookie && len(pending) > 1 {
		pending = pending[1:]
		value = a.sealLogin(pending)
	}
	if len(pending) == 0 {
		clearCookie(w, loginCookie)
		return
	}
	newest := time.Unix(pending[len(pending)-1].At, 0)
	http.SetCookie(w, &http.Cookie{
		Name:     loginCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   max(1, int(newest.Add(loginLife).Sub(a.now()).Seconds())),
		HttpOnly: true,
		Secure:   true,
		// The callback is a top-level GET from the provider's site, which Lax
		// sends and Strict would not.
		SameSite: http.SameSiteLaxMode,
	})
}

// safeReturnTo returns the path if it is one on this site and "/" otherwise.
// A browser takes `//host` and `/\host` for another host, and ignores tabs
// and line breaks inside a URL, so a path is accepted only when it starts
// with a single slash and holds nothing but visible ASCII and no backslash.
// A path into /auth is refused as well, so a sign-in cannot send itself round
// again.
func safeReturnTo(s string) string {
	if s == "" || len(s) > 512 || s[0] != '/' || (len(s) > 1 && s[1] == '/') {
		return "/"
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= 0x20 || c >= 0x7f || c == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	if p := u.Path; p == "/auth" || strings.HasPrefix(p, "/auth/") {
		return "/"
	}
	return s
}

// randomString is 256 random bits as base64url.
func randomString() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// redirect sends the browser on with 303, so a POST is never repeated.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

// unavailablePath is where a sign-in that cannot start or finish just now
// sends the browser: the site, which says so and that trying again in a
// few minutes helps.
const unavailablePath = "/?sign_in=unavailable"

// signInUnavailable answers a navigation that cannot go on: the provider's
// discovery document cannot be read, the Login client is not configured,
// or the server has no randomness. A bare 503 page in English, with no way
// back, is what the person saw before.
func signInUnavailable(w http.ResponseWriter) {
	redirect(w, unavailablePath)
}
