// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/metrics"
	"github.com/asterfield-dev/framy/internal/web"
)

// Sign-in for devices (docs/agents.md, Sign-in): the device authorization
// grant of RFC 8628, so `framy login` works wherever the agent runs, a
// laptop, a container or a server over SSH, with no redirect to it.
//
//	POST /auth/device                  {client, label} -> device_code, user_code, the link
//	POST /auth/device/token            {device_code}  -> a pending answer, or the token once
//	GET  /api/device/{user_code}       what the /link page shows the signed-in person
//	POST /api/device/{user_code}/approve
//	POST /api/device/{user_code}/deny
//
// The CLI's token is "fy_" and 43 characters of base64url, a session of
// kind cli that lasts CLISessionLife from its last use. Nothing of the flow
// is logged: no code, no token, no label.
const (
	// CLISessionLife is how long a CLI's session lasts after it was last
	// used: find moves its end when it is renewEvery stale, so an agent
	// that works every few weeks never has to sign in again.
	CLISessionLife = 90 * 24 * time.Hour
	// cliPrefix starts a CLI's token, so a bearer token says its kind and a
	// leaked one is easy to find in a log or a repository.
	cliPrefix = agentapi.TokenPrefix
	// deviceLife is how long a device code waits for the person.
	deviceLife = 10 * time.Minute
	// pollInterval is the seconds the CLI waits between polls, which
	// web.ClassDevicePoll holds it to per device code. A poll over that is
	// answered slow_down with slowDownStep more (RFC 8628, 3.5).
	pollInterval = int(web.DevicePollEvery / time.Second)
	slowDownStep = 5
	// maxLabel bounds the label and the client a device says of itself, in
	// characters, as the columns do.
	maxLabel = agentapi.MaxLabel
	// userCodeLen is the characters of a user code, shown in two groups of
	// four.
	userCodeLen = 8
	// linkPath is the site's page that answers a device code (#66).
	linkPath = "/link"
)

// userCodeAlphabet is RFC 8628's (6.1): twenty consonants, so a code spells
// no word and has no digit to mistake for a letter. Eight of them are about
// 2.6e10 codes, about 2^34.6, which is enough behind web.ClassDevice's
// limit on the routes that answer a code, by address and by person.
const userCodeAlphabet = agentapi.UserCodeAlphabet

// newUserCode draws a user code, without the dash.
func newUserCode() (string, error) {
	// Bytes at or above the largest multiple of the alphabet's length are
	// drawn again, so every character is as likely as the next.
	limit := byte(256 - 256%len(userCodeAlphabet))
	out := make([]byte, 0, userCodeLen)
	var buf [16]byte
	for len(out) < userCodeLen {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b < limit && len(out) < userCodeLen {
				out = append(out, userCodeAlphabet[int(b)%len(userCodeAlphabet)])
			}
		}
	}
	return string(out), nil
}

// normalUserCode reads a user code as a person may type it: either case,
// with or without the dash or spaces. ok is false for anything that cannot
// be a code.
func normalUserCode(s string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch {
		case r == '-' || r == ' ':
		case r < utf8.RuneSelf && strings.IndexByte(userCodeAlphabet, byte(r)) >= 0:
			b.WriteRune(r)
		default:
			return "", false
		}
		if b.Len() > userCodeLen {
			return "", false
		}
	}
	if b.Len() != userCodeLen {
		return "", false
	}
	return b.String(), true
}

// showUserCode writes a code as XXXX-XXXX.
func showUserCode(code string) string { return code[:4] + "-" + code[4:] }

// The kinds of code a device sign-in keeps, as codeHash names them.
const (
	deviceCodeKind = "device"
	userCodeKind   = "user"
)

// codeHash is how a code of a device sign-in is kept and looked up:
// HMAC-SHA256 under deviceKey, which only this stack's Login client secret
// gives. A user code is 8 letters of 20, about 2^34.6 values: a plain hash
// of it is undone by trying them all, and whoever read device_login could
// then answer someone's pending sign-in into their own account. The device
// code is 256 random bits and needs no key, but is kept the same way. kind
// keeps the two apart. A new client secret makes the sign-ins under way
// unknown, which costs ten minutes at most.
func (a *Auth) codeHash(kind, code string) [32]byte {
	m := hmac.New(sha256.New, a.deviceKey)
	m.Write([]byte(kind))
	m.Write([]byte{0})
	m.Write([]byte(code))
	var out [32]byte
	copy(out[:], m.Sum(nil))
	return out
}

// isCLIToken reports whether a bearer token is a CLI's: the prefix and
// agentapi.TokenLen characters. A site's or the Mini App's token is 43
// characters of base64url and may start with the prefix as well.
func isCLIToken(tok string) bool {
	return len(tok) == agentapi.TokenLen && strings.HasPrefix(tok, cliPrefix)
}

// newCLIToken makes a CLI's token and its hash. The hash is of the whole
// token, prefix included.
func newCLIToken() (string, [32]byte, error) {
	secret, _, err := newToken()
	if err != nil {
		return "", [32]byte{}, err
	}
	token := cliPrefix + secret
	return token, sha256.Sum256([]byte(token)), nil
}

// clean keeps what a device says of itself fit to show on the page that
// asks the person to confirm it. Control characters (Cc), format characters
// (Cf: the marks that turn the direction of text, zero-width characters,
// the soft hyphen, tags, the byte order mark) and the line and paragraph
// separators (Zl, Zp) are removed, so a label can neither read as another
// string, carry text nobody sees, nor start a line of its own under the
// device's words; invalid UTF-8 goes with them. What is left is kept as
// sent, up to max characters.
func clean(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(s, "") {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if n == max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// country is the country of the request's address as Cloudflare's edge
// says it in CF-IPCountry, believed only from a trusted proxy (web.FromProxy):
// two letters, T1 for Tor, "" when unknown.
func country(r *http.Request) string {
	if !web.FromProxy(r) {
		return ""
	}
	c := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry")))
	if c == "XX" || !countryCode.MatchString(c) {
		return ""
	}
	return c
}

var countryCode = regexp.MustCompile(`^([A-Z]{2}|T1)$`)

// DeviceStart is POST /auth/device: it starts a device sign-in for the CLI
// and answers agentapi.DeviceCode. It needs the site's sign-in, where the
// person confirms the code: without it the answer is 503 unavailable.
func (a *Auth) DeviceStart() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req agentapi.DeviceStart
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		if !a.SiteEnabled() {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		now := a.now()
		d := DeviceLogin{
			Client:  clean(req.Client, maxLabel),
			Label:   clean(req.Label, maxLabel),
			Country: country(r),
			Created: now,
			Expires: now.Add(deviceLife),
		}
		var device, user string
		var err error
		// A user code another sign-in holds is drawn again; three in a row
		// would take a table of billions.
		for range 3 {
			var userCode string
			if device, _, err = newToken(); err != nil {
				break
			}
			if userCode, err = newUserCode(); err != nil {
				break
			}
			d.DeviceHash, d.UserHash = a.codeHash(deviceCodeKind, device), a.codeHash(userCodeKind, userCode)
			if err = a.sessions.StartDevice(r.Context(), d); !errors.Is(err, ErrUserCodeTaken) {
				user = userCode
				break
			}
		}
		if err != nil {
			a.log.Error("start a device sign-in", "error", err)
			metrics.DeviceLogins.Inc("error")
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		metrics.DeviceLogins.Inc("started")
		link := a.origin + linkPath
		writeJSON(w, http.StatusOK, agentapi.DeviceCode{
			DeviceCode:              device,
			UserCode:                showUserCode(user),
			VerificationURI:         link,
			VerificationURIComplete: link + "?c=" + url.QueryEscape(showUserCode(user)),
			ExpiresIn:               int(deviceLife.Seconds()),
			Interval:                pollInterval,
		})
	})
}

// DevicePoll is POST /auth/device/token. Until the person answers it is
// 400 authorization_pending; a refusal is 400 access_denied; a code that
// expired, was never made or already gave its token is 400 expired_token.
// Once approved, the next poll answers agentapi.DeviceToken, and only that
// one. Polling faster than the interval is refused before it gets here, by
// web.ClassDevicePoll keyed by pollKey, with PollRefused's slow_down.
func (a *Auth) DevicePoll() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req agentapi.DevicePoll
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeviceCode == "" {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		// Without the site no sign-in was started here, and there is no key
		// to look one up by.
		if !a.SiteEnabled() {
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		_, ok := hashToken(req.DeviceCode)
		hash := a.codeHash(deviceCodeKind, req.DeviceCode)
		if !ok {
			metrics.DeviceLogins.Inc("expired")
			writeDeviceError(w, agentapi.Error{Code: agentapi.ErrExpiredToken, Message: "this device code is not known; run framy login again"})
			return
		}
		now := a.now()
		token, tokenHash, err := newCLIToken()
		if err != nil {
			a.log.Error("random for a device sign-in", "error", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		expires := now.Add(CLISessionLife)
		p, err := a.sessions.PollDevice(r.Context(), hash, now, Session{
			Hash: tokenHash, Created: now, Expires: expires,
		})
		if err != nil {
			a.log.Error("poll a device sign-in", "error", err)
			metrics.DeviceLogins.Inc("error")
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		switch {
		case p.State == "":
			metrics.DeviceLogins.Inc("expired")
			writeDeviceError(w, agentapi.Error{Code: agentapi.ErrExpiredToken, Message: "the device code expired or was used; run framy login again"})
		case p.State == DevicePending:
			writeDeviceError(w, agentapi.Error{Code: agentapi.ErrAuthorizationPending, Message: "waiting for the person to confirm the code"})
		case p.State == DeviceDenied:
			writeDeviceError(w, agentapi.Error{Code: agentapi.ErrAccessDenied, Message: "the person refused the sign-in"})
		default:
			metrics.DeviceLogins.Inc("issued")
			writeJSON(w, http.StatusOK, agentapi.DeviceToken{
				Token:     token,
				TokenType: "Bearer",
				ExpiresIn: int(expires.Sub(now).Seconds()),
				UserID:    p.UserID,
			})
		}
	})
}

// pollKey is web.KeyedBy of POST /auth/device/token: the SHA-256 of the
// device code in the body, so the limiter keeps no code, only its hash. A
// body that names no code of the right form is not counted by key: the
// handler refuses it without asking the database. The body is put back for
// the handler.
func pollKey(r *http.Request) string {
	b, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(b), r.Body))
	if err != nil {
		return ""
	}
	var req agentapi.DevicePoll
	if json.Unmarshal(b, &req) != nil {
		return ""
	}
	h, ok := hashToken(req.DeviceCode)
	if !ok {
		return ""
	}
	return string(h[:])
}

// PollRefused is web.OnLimitWith of POST /auth/device/token: a poll over
// web.ClassDevicePoll's bucket of its device code is RFC 8628's slow_down,
// JSON with the interval to wait, never the limiter's plain 429.
func PollRefused() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		metrics.DeviceLogins.Inc("slow_down")
		writeDeviceError(w, agentapi.Error{
			Code: agentapi.ErrSlowDown, Message: "polling too fast", Interval: pollInterval + slowDownStep,
		})
	})
}

// RFC 8628 answers every refusal of the token endpoint with 400.
func writeDeviceError(w http.ResponseWriter, e agentapi.Error) {
	writeJSON(w, http.StatusBadRequest, e)
}

// deviceOf reads the {user_code} of the path and finds its sign-in for the
// person: one still waiting, or one this person answered. Anything else,
// another person's answer included, is 404 not_found, and nothing of it is
// said.
func (a *Auth) deviceOf(w http.ResponseWriter, r *http.Request, userID int64) ([32]byte, DeviceLogin, bool) {
	code, ok := normalUserCode(r.PathValue("code"))
	if !ok || !a.SiteEnabled() {
		writeError(w, http.StatusNotFound, "not_found")
		return [32]byte{}, DeviceLogin{}, false
	}
	hash := a.codeHash(userCodeKind, code)
	d, found, err := a.sessions.FindDevice(r.Context(), hash, a.now())
	switch {
	case err != nil:
		a.log.Error("find a device sign-in", "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return hash, DeviceLogin{}, false
	case !found || (d.State != DevicePending && d.UserID != userID):
		writeError(w, http.StatusNotFound, "not_found")
		return hash, DeviceLogin{}, false
	}
	return hash, d, true
}

// DeviceShow is GET /api/device/{user_code}: what the /link page shows the
// signed-in person before they answer, agentapi.DeviceRequest, with the
// country of the request that started the sign-in beside the person's own,
// so the page can say when they differ (RFC 8628, 5.4: a code sent to the
// person by someone else).
func (a *Auth) DeviceShow() http.Handler {
	return a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, _ := a.Person(r)
		_, d, ok := a.deviceOf(w, r, userID)
		if !ok {
			return
		}
		if d.State != DevicePending {
			// Answered already: the page has nothing left to ask.
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		code, _ := normalUserCode(r.PathValue("code"))
		writeJSON(w, http.StatusOK, agentapi.DeviceRequest{
			UserCode:    showUserCode(code),
			Label:       d.Label,
			Client:      d.Client,
			Country:     d.Country,
			YourCountry: country(r),
			CreatedAt:   d.Created,
			ExpiresAt:   d.Expires,
		})
	}))
}

// DeviceAnswer is POST /api/device/{user_code}/approve, or /deny when
// approve is false: the signed-in person answers a sign-in that waits, and
// the CLI's next poll learns it. A sign-in is answered once: the same answer
// again from the same person is 204 as the first while the CLI has not
// taken it, anything else 404. The poll that takes it deletes the row, and
// the code is 404 from then on.
func (a *Auth) DeviceAnswer(approve bool) http.Handler {
	want, result := DeviceDenied, "denied"
	if approve {
		want, result = DeviceApproved, "approved"
	}
	return a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Context().Value(personKey{}).(caller)
		hash, d, ok := a.deviceOf(w, r, c.user)
		if !ok {
			return
		}
		if d.State != DevicePending {
			if d.State == want {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		answered, err := a.sessions.AnswerDevice(r.Context(), hash, Session{Hash: c.hash, UserID: c.user, Sub: c.sub}, approve, a.now())
		switch {
		case err != nil:
			a.log.Error("answer a device sign-in", "error", err)
			metrics.DeviceLogins.Inc("error")
			writeError(w, http.StatusServiceUnavailable, "unavailable")
		case !answered:
			// Answered or gone between the read and the write.
			writeError(w, http.StatusNotFound, "not_found")
		default:
			metrics.DeviceLogins.Inc(result)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}
