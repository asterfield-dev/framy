// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// Signing in by itself (docs/design.md, Accounts; the account's contract calls
// it the same): whoever is signed in to one site of the family is signed in
// here when they open framy. The page sees the account's mark in the browser
// and goes to `/auth/login?silent=1` before it shows anything (boot.js). The
// person asked for nothing, so nothing that goes wrong on the way is said:
// the browser lands where it was, signed in or not.
//
// That a sign-in is silent stands in the signed login cookie
// (loginState.Silent), so its callback cannot be told so by an address.

const (
	// healthWait is how long a page may wait to hear that the account
	// answers. Without the question a browser would stand before the error
	// page of the account's tunnel in place of a site that works.
	healthWait = 2 * time.Second
	// healthFor is how long one answer is everybody's.
	healthFor = 2 * time.Second
)

// health is what an upstream's /healthz said last. One question is under way
// at most, whoever comes meanwhile waits for its answer, and it has one
// within healthWait: an account that hangs holds up nobody longer, however
// many come.
type health struct {
	mu sync.Mutex
	// at is when it was heard and prov the provider, nil when it is down.
	at   time.Time
	prov *provider
	// asking is closed when the question under way is answered, nil when
	// there is none.
	asking chan struct{}
}

// alive is the provider when its /healthz answers 200 now, or did less than
// healthFor ago, else nil.
func (u *upstream) alive(ctx context.Context) *provider {
	h := &u.health
	h.mu.Lock()
	if age := u.now().Sub(h.at); h.asking == nil && age >= 0 && age < healthFor {
		defer h.mu.Unlock()
		return h.prov
	}
	if h.asking == nil {
		h.asking = make(chan struct{})
		// Not of this visitor's request: the others wait for it too.
		go u.askHealth(h.asking)
	}
	answered := h.asking
	h.mu.Unlock()
	select {
	case <-answered:
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.prov
	case <-ctx.Done():
		return nil
	}
}

func (u *upstream) askHealth(answered chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), healthWait)
	defer cancel()
	var p *provider
	if u.healthy(ctx) {
		// Read past u.mu, which a sign-in may hold for reachTimeout.
		if p = u.prov.Load(); p == nil {
			if read, err := u.read(ctx); err == nil {
				u.prov.CompareAndSwap(nil, read)
				p = read
			}
		}
	}
	u.health.mu.Lock()
	defer u.health.mu.Unlock()
	u.health.at, u.health.prov, u.health.asking = u.now(), p, nil
	close(answered)
}

func (u *upstream) healthy(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.issuer+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := u.http.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	return res.StatusCode == http.StatusOK
}

// isSilent reports whether the page came to sign in by itself.
func isSilent(r *http.Request) bool { return r.URL.Query().Get("silent") == "1" }

// staysHome says why a browser that came to sign in by itself is not sent to
// the account, "" when it is.
func (a *Auth) staysHome(r *http.Request) string {
	if a.account == nil {
		return "off"
	}
	if left(r) {
		// They signed out here. The next way in asks who they are
		// (prompt=login), and that takes a press.
		return "left"
	}
	switch _, in, err := a.identify(r); {
	case err != nil:
		a.log.Error("look up a session before a silent sign-in", "error", err)
		return "error"
	case in:
		// Somebody signed in meanwhile, in another tab, or the address was
		// opened by a link: whoever is here stays.
		return "here"
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		if hash, ok := hashToken(c.Value); ok {
			// "Sign out everywhere", or an end to this browser in the
			// settings of another one, would last until the next look at
			// the page if it came back by itself.
			out, err := a.sessions.PutOut(r.Context(), hash)
			if err != nil {
				a.log.Error("look up how a session ended", "error", err)
				return "error"
			}
			if out {
				return "left"
			}
		}
	}
	return ""
}

// stay sends a browser that came to sign in by itself back to its page.
func stay(w http.ResponseWriter, why, to string) {
	metrics.AuthResults.Inc("asterfield_silent_" + why)
	redirect(w, to)
}

// loginLimited and callbackLimited answer a browser over its rate limit: the
// page says to try again in a few minutes, but not to somebody who did not
// try anything.
func (a *Auth) loginLimited() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSilent(r) {
			stay(w, "limited", safeReturnTo(r.URL.Query().Get("return_to")))
			return
		}
		signInUnavailable(w)
	})
}

func (a *Auth) callbackLimited(way string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to, silent := a.silentBack(r, way); silent {
			stay(w, "limited", to)
			return
		}
		signInUnavailable(w)
	})
}

// silentBack says where the page was that began the sign-in this callback
// belongs to, when it began it by itself.
func (a *Auth) silentBack(r *http.Request, way string) (to string, silent bool) {
	pending, _ := a.readLogins(r)
	st, ok, _ := takeLogin(pending, way, r.URL.Query().Get("state"))
	return safeReturnTo(st.ReturnTo), ok && st.Silent
}
