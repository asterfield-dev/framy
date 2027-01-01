// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// The Asterfield account (docs/design.md, Accounts): one sign-in for every
// service of the family, an OpenID Connect provider framy is a client of.
// It takes the place of Telegram Login on the site while it is configured,
// and changes nothing of who a person is: the account sends the Telegram
// number of its main Telegram (`telegram_id`), and that number is the person
// here, the same one the bot and the Mini App know. Whose works and keys a
// session opens is decided by the number in the fresh token alone.
//
// Beside the number framy keeps `sub`, the account's own number for the
// person in framy, with the Telegrams of the account (asterfield_person), and
// which sessions came of it. It serves two things: the account's events,
// which name only the sub, and telling a person who made another Telegram
// their main one that framy now opens as that one. The works stay with the
// Telegram they were made as, and come back with it.
const (
	asterfieldWay = "asterfield"
	// AsterfieldCallbackPath and AsterfieldEventsPath are registered with
	// the account, letter by letter.
	AsterfieldCallbackPath = "/auth/asterfield/callback"
	AsterfieldEventsPath   = "/auth/asterfield/events"
	// asterfieldRecheck is how long an answer of the account's server is
	// taken as a sign that it is up.
	asterfieldRecheck = 30 * time.Second
	// leftCookie marks a browser that signed out of framy. The account may
	// still be signed in there, when it could not be reached or the page was
	// closed on the way, and would let the next press of Sign in through
	// without a page: on a shared computer the person who signed out would be
	// back in with one press of somebody else's. So the next sign-in asks the
	// account to sign in anew.
	leftCookie = "__Host-framy_left"
	// maxEvent bounds an event's body. A token is about a kilobyte.
	maxEvent = 16 << 10
	// maxSID bounds the name of a session of the account.
	maxSID = 200
)

var asterfieldScopes = []string{oidc.ScopeOpenID, "telegram"}

// Accounts is what framy keeps of the Asterfield account. *PGSessions is
// one: what it does ends sessions.
type Accounts interface {
	// SignIn writes that the account signed in as the person, who exists in
	// core already, and ends the sessions and device sign-ins of the account
	// that belong to anyone else. other reports that its last sign-in was for
	// another person, or, at its first one, that one of its other Telegrams
	// has works or keys here: either way these are not the ones the person
	// may expect to see. A sign-in from before the person signed out of it, or
	// before the last change of their Telegrams framy knows of, is ErrSignedOut
	// and writes nothing.
	SignIn(ctx context.Context, in AccountSignIn, now time.Time) (other bool, err error)
	// Apply does what an event asks, once: an event with a jti seen before
	// changes nothing and is not an error. It says how many sessions ended.
	// Only what began by the event's At ends, and no sign-in from before it
	// makes a session afterwards: both SignIn and Sessions.Create refuse it.
	// What the account said before it said the last does nothing.
	Apply(ctx context.Context, e AccountEvent, now time.Time) (ended int64, err error)
	// Account is the id_token the live session with this hash was made with;
	// ok is false for a session that did not come of the account.
	Account(ctx context.Context, hash [32]byte) (idToken string, ok bool, err error)
}

// AccountSignIn is a sign-in whose id_token was verified.
type AccountSignIn struct {
	// Sub is the account and SID its session.
	Sub, SID string
	// UserID is the main Telegram, and Also the account's others.
	UserID int64
	Also   []int64
	// Version is as in AccountEvent.
	Version int64
	// At is the token's iat.
	At time.Time
}

// EventKind is what happened to an account.
type EventKind string

const (
	// EventLogout is "sign out everywhere" in the account, a way to sign in
	// taken off it, or framy disconnected there: every session of the person
	// ends. With a SID one session of the account ended, and only what came
	// of it does here.
	EventLogout EventKind = "logout"
	// EventIdentities is a change of the account's Telegrams: the sessions
	// for a number that is not its main one any more end, and the next
	// sign-in is for the new one.
	EventIdentities EventKind = "identities"
	// EventMerged is two accounts made one: From's sessions are the
	// account's now. The works of the two Telegram numbers stay apart.
	EventMerged EventKind = "merged"
	// EventDeleted is the account gone: its sessions end and its number is
	// forgotten. The person's works stay theirs, with their Telegram.
	EventDeleted EventKind = "deleted"
)

// eventKinds are the names of the events as the account sends them. They are
// names, not addresses, and stay when the domain changes.
var eventKinds = map[string]EventKind{
	"http://schemas.openid.net/event/backchannel-logout": EventLogout,
	"https://asterfield.dev/events/identities-changed":   EventIdentities,
	"https://asterfield.dev/events/account-merged":       EventMerged,
	"https://asterfield.dev/events/account-deleted":      EventDeleted,
}

// AccountEvent is an event of the account whose token was verified.
type AccountEvent struct {
	Kind EventKind
	// ID is the token's jti.
	ID, Sub string
	// At is when it happened (`toe`), in whole seconds. It may come days
	// later.
	At time.Time
	// SID is the one session of the account EventLogout is about, "" for
	// all. Own says that the person signed out in that browser themselves:
	// what they let in from it goes on.
	SID string
	Own bool
	// Disconnected says of EventLogout that the person disconnected framy
	// there. Should they come back, it is with another sub.
	Disconnected bool
	// UserID is the main Telegram of EventIdentities and EventMerged, 0 for
	// none, and Telegrams all of them. Of EventLogout for all sessions
	// Telegrams are those there were.
	UserID    int64
	Telegrams []int64
	// Version is the account's count of its changes, 0 when it says none.
	Version int64
	// From is the other sub of EventMerged.
	From string
}

// AsterfieldCallback is the account's redirect back, with the same checks as
// Callback. The person is the token's `telegram_id`; an account without a
// Telegram is sent back with `/?sign_in=telegram`.
func (a *Auth) AsterfieldCallback() http.Handler { return a.callback(a.account) }

// accountClaims are the parts of the account's id_token this package reads.
type accountClaims struct {
	SID              string          `json:"sid"`
	TelegramID       json.RawMessage `json:"telegram_id"`
	TelegramIDs      json.RawMessage `json:"telegram_ids"`
	Version          int64           `json:"identities_version"`
	TelegramName     string          `json:"telegram_name"`
	TelegramUsername string          `json:"telegram_username"`
}

// asterfieldPerson takes the person from the account's id_token. core hears
// the number alone: the names and the language in the token came from there.
func (a *Auth) asterfieldPerson(ctx context.Context, idToken *oidc.IDToken, rawID string) (signedIn, *failure) {
	var c accountClaims
	if err := idToken.Claims(&c); err != nil {
		return signedIn{}, &failure{reason: "failed", result: "claims", err: err}
	}
	sub, ok := parseSub(idToken.Subject)
	switch {
	case !ok:
		return signedIn{}, &failure{reason: "failed", result: "claims", err: errors.New("the id_token's sub is not a UUID")}
	case idToken.IssuedAt.IsZero():
		return signedIn{}, &failure{reason: "failed", result: "claims", err: errors.New("the id_token has no iat")}
	case len(c.SID) > maxSID:
		return signedIn{}, &failure{reason: "failed", result: "claims", err: errors.New("the id_token's sid is too long")}
	}
	if raw := string(c.TelegramID); raw == "" || raw == "null" {
		// Whoever this sub was before: without the number there is nobody
		// to open framy as.
		return signedIn{}, &failure{reason: "telegram", result: "no_telegram"}
	}
	id, ok := telegramID(c.TelegramID)
	if !ok {
		return signedIn{}, &failure{reason: "failed", result: "claims", err: errors.New("the id_token's telegram_id is not a Telegram number")}
	}
	if err := a.people.Touch(ctx, tg.User{ID: id}, nil); err != nil {
		return signedIn{}, &failure{reason: "failed", result: "error", err: fmt.Errorf("record the person in core: %w", err)}
	}
	in := AccountSignIn{Sub: sub, SID: c.SID, UserID: id, Also: otherTelegrams(c.TelegramIDs, id), Version: c.Version, At: idToken.IssuedAt}
	other, err := a.accounts.SignIn(ctx, in, a.now())
	if errors.Is(err, ErrSignedOut) {
		return signedIn{}, signedOutSince()
	}
	if err != nil {
		return signedIn{}, &failure{reason: "failed", result: "error", err: fmt.Errorf("record the account: %w", err)}
	}
	if other {
		a.ForgetAll()
	}
	name := strings.TrimSpace(c.TelegramName)
	if name == "" {
		name = c.TelegramUsername
	}
	if name != "" {
		if err := a.people.SetName(ctx, id, name); err != nil {
			a.log.Warn("keep the name of a sign-in", "error", err)
		}
	}
	return signedIn{user: id, began: in.At, sub: sub, sid: c.SID, idToken: rawID, other: other}, nil
}

// signedOutSince refuses a sign-in from before the person signed out: the
// page says that it expired, and another one works.
func signedOutSince() *failure {
	return &failure{reason: "expired", result: "signed_out", err: ErrSignedOut}
}

// otherTelegrams are the account's Telegrams beside the main one. They open
// nothing here: framy looks whether one of them has been here, and ends their
// sessions when the person signs out everywhere. So a list that cannot be
// read is an empty one and refuses nobody.
func otherTelegrams(raw json.RawMessage, main int64) []int64 {
	var all []json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	var out []int64
	for _, one := range all {
		if id, ok := telegramID(one); ok && id != main {
			out = append(out, id)
		}
	}
	return out
}

// subForm is a UUID as the account writes it.
var subForm = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// parseSub reads the account's number for a person, in the one form it is
// kept in.
func parseSub(s string) (string, bool) {
	s = strings.ToLower(s)
	return s, subForm.MatchString(s)
}

// otherPerson is where a sign-in as another Telegram than the last time
// lands: the page the person came from, which says so. Any other path is not
// gone on with: a run of the library is the other person's, and the start of
// connecting OpenRouter would give the key to somebody the browser has not
// been told about.
func otherPerson(to string) string {
	u, err := url.Parse(to)
	if err != nil || (u.Path != "/" && u.Path != "/library" && u.Path != linkPath) {
		return "/?sign_in=other"
	}
	q := u.Query()
	q.Set("sign_in", "other")
	u.RawQuery = q.Encode()
	return u.String()
}

// signedOut clears the session's cookie and, with the account, remembers
// that this browser signed out (leftCookie): the way through the account
// (signOutOfAccount) may not have been gone to its end.
func (a *Auth) signedOut(w http.ResponseWriter) {
	clearCookie(w, SessionCookie)
	if a.account == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     leftCookie,
		Value:    "1",
		Path:     "/",
		MaxAge:   int(SessionLife.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// accountSession is what signing out needs of the site session it ends.
type accountSession struct {
	// ours: it came of the account, whose idToken says which session there.
	ours    bool
	idToken string
}

// cameOfAccount reads, before it ends, whether the site session of the
// request came of the account. A token of the Mini App or of a CLI did not
// come of a session of this browser, and signs nobody out of it.
func (a *Auth) cameOfAccount(r *http.Request) (accountSession, error) {
	if a.account == nil {
		return accountSession{}, nil
	}
	kind, hash, ok := credential(r)
	if !ok || kind != KindSite {
		return accountSession{}, nil
	}
	tok, ours, err := a.accounts.Account(r.Context(), hash)
	return accountSession{ours: ours, idToken: tok}, err
}

// SignedOut is the answer to a sign-out of framy whose session came of the
// Asterfield account. The account may be open in this browser still, and on a
// shared computer the next person would be in it with one press, here and in
// every other service.
type SignedOut struct {
	// Account is where the browser goes next: it signs out of the account
	// there and comes back to framy.
	Account string `json:"account,omitempty"`
	// AccountOpen: the account did not answer, so the person has to sign out
	// of it themselves. They are out of framy.
	AccountOpen bool `json:"account_open,omitempty"`
}

// signOutOfAccount answers a sign-out that is done: 204 when the account has
// no part in it, else SignedOut. The account is asked at this moment whether
// it is there, since its tunnel's error page would be the last thing the
// person sees and would not say that they are out of framy.
func (a *Auth) signOutOfAccount(w http.ResponseWriter, r *http.Request, s accountSession) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.ours {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	out := SignedOut{AccountOpen: true}
	p, err := a.account.ask(r.Context(), 0)
	if err != nil {
		a.log.Warn("the account cannot be reached to sign out of it", "error", err)
	} else if p.endSession != "" && s.idToken != "" {
		out = SignedOut{Account: p.endSession + "?" + url.Values{
			"id_token_hint": {s.idToken}, "post_logout_redirect_uri": {a.origin},
		}.Encode()}
	}
	writeJSON(w, http.StatusOK, out)
}

// left reports whether this browser signed out of framy and has not signed
// in since.
func left(r *http.Request) bool {
	_, err := r.Cookie(leftCookie)
	return err == nil
}

// AsterfieldEvents is POST /auth/asterfield/events: the account's server
// says what happened to an account, as OpenID Connect Back-Channel Logout
// does, in a signed token. The answer is 204 once it is done, also for one
// done before, and for a kind of event framy does not know, which a newer
// account may send; 400 to a token that is not the account's, not for framy
// or not an event; 503 when framy cannot tell or cannot write, and the
// account sends it again.
func (a *Auth) AsterfieldEvents() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		p, err := a.account.provider(r.Context())
		if err != nil {
			a.log.Warn("the account cannot be reached to check an event", "error", err)
			metrics.AccountEvents.Inc("unavailable")
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		e, err := a.readEvent(r, p)
		if err != nil {
			a.log.Warn("an event of the account refused", "error", err)
			metrics.AccountEvents.Inc("refused")
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if e.Kind == "" {
			metrics.AccountEvents.Inc("unknown")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		ended, err := a.accounts.Apply(r.Context(), e, a.now())
		if err != nil {
			a.log.Error("apply an event of the account", "event", e.Kind, "error", err)
			metrics.AccountEvents.Inc("error")
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		a.ForgetAll()
		metrics.AccountEvents.Inc(string(e.Kind))
		a.log.Info("an event of the account", "event", e.Kind, "ended", ended)
		w.WriteHeader(http.StatusNoContent)
	})
}

// readEvent verifies the `logout_token` of the request: the signature, the
// issuer, the audience and the end by the id_token's verifier, and the rest
// here. An id_token is no event and an event no id_token: the one has a
// nonce and no `events`, the other the reverse and its own `typ`. A good
// token about something framy does not know is an event with no Kind.
func (a *Auth) readEvent(r *http.Request, p *provider) (AccountEvent, error) {
	raw := r.PostFormValue("logout_token")
	if raw == "" {
		return AccountEvent{}, errors.New("no logout_token")
	}
	ctx := oidc.ClientContext(r.Context(), a.account.http)
	tok, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return AccountEvent{}, err
	}
	if typ := tokenType(raw); typ != "logout+jwt" {
		return AccountEvent{}, fmt.Errorf("the token's typ is %.40q", typ)
	}
	var c struct {
		IssuedAt *json.Number               `json:"iat"`
		Happened *json.Number               `json:"toe"`
		ID       string                     `json:"jti"`
		SID      string                     `json:"sid"`
		Nonce    json.RawMessage            `json:"nonce"`
		Events   map[string]json.RawMessage `json:"events"`
	}
	if err := tok.Claims(&c); err != nil {
		return AccountEvent{}, fmt.Errorf("read the claims: %w", err)
	}
	// An account that does not say when it happened says when it wrote so.
	e := AccountEvent{ID: c.ID, At: tok.IssuedAt}
	if c.Happened != nil {
		at, err := c.Happened.Float64()
		if err != nil || at < 1 || at > 1<<40 {
			return AccountEvent{}, errors.New("toe is not a time")
		}
		e.At = time.Unix(int64(at), 0)
	}
	var ok bool
	e.Sub, ok = parseSub(tok.Subject)
	switch {
	case !ok:
		return AccountEvent{}, errors.New("the sub is not a UUID")
	case c.IssuedAt == nil || tok.IssuedAt.After(a.now().Add(time.Minute)):
		return AccountEvent{}, errors.New("no iat, or one in the future")
	case e.At.After(a.now().Add(time.Minute)):
		// It would end, and refuse, sign-ins that are still to come.
		return AccountEvent{}, errors.New("a toe in the future")
	case len(c.SID) > maxSID:
		return AccountEvent{}, errors.New("a sid too long")
	case c.ID == "" || len(c.ID) > 128:
		return AccountEvent{}, errors.New("no jti, or one too long")
	case c.Nonce != nil:
		return AccountEvent{}, errors.New("an event has no nonce")
	case len(c.Events) != 1:
		return AccountEvent{}, fmt.Errorf("%d events in one token", len(c.Events))
	}
	for name, body := range c.Events {
		if e.Kind, ok = eventKinds[name]; !ok {
			return e, nil
		}
		var b struct {
			TelegramID   json.RawMessage `json:"telegram_id"`
			TelegramIDs  json.RawMessage `json:"telegram_ids"`
			Version      int64           `json:"identities_version"`
			From         string          `json:"from"`
			Own          bool            `json:"own"`
			Disconnected bool            `json:"disconnected"`
		}
		if err := json.Unmarshal(body, &b); err != nil {
			return AccountEvent{}, fmt.Errorf("read the event %s: %w", e.Kind, err)
		}
		switch e.Kind {
		case EventLogout:
			e.SID, e.Own = c.SID, b.Own && c.SID != ""
			if c.SID == "" {
				e.Telegrams, e.Disconnected = otherTelegrams(b.TelegramIDs, 0), b.Disconnected
			}
		case EventIdentities, EventMerged:
			if e.Kind == EventMerged {
				if e.From, ok = parseSub(b.From); !ok || e.From == e.Sub {
					return AccountEvent{}, errors.New("from is not another account")
				}
			}
			e.Telegrams, e.Version = otherTelegrams(b.TelegramIDs, 0), b.Version
			if s := string(b.TelegramID); s == "" || s == "null" {
				break
			}
			if e.UserID, ok = telegramID(b.TelegramID); !ok {
				return AccountEvent{}, errors.New("telegram_id is not a Telegram number")
			}
			if !slices.Contains(e.Telegrams, e.UserID) {
				e.Telegrams = append(e.Telegrams, e.UserID)
			}
		}
	}
	return e, nil
}

// tokenType is the `typ` of a JWT's header, in lower case and without the
// "application/" a media type may be written with (RFC 7515, 4.1.9).
func tokenType(raw string) string {
	head, _, _ := strings.Cut(raw, ".")
	b, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return ""
	}
	var h struct {
		Type string `json:"typ"`
	}
	if json.Unmarshal(b, &h) != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(h.Type), "application/")
}
