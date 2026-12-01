// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// Sessions in the settings (docs/agents.md): every session of the person on
// this stack, browsers, the Mini App and agents alike, and an end to each.
//
//	GET    /api/sessions        agentapi.Sessions, the request's own marked current
//	DELETE /api/sessions/{id}   ends one of the person's own; any other id is 404

// publicID is the text form of a UUID, which a session's public id is.
// Anything else is no session of anyone's, and is not asked of the database.
var publicID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ListSessions is GET /api/sessions.
func (a *Auth) ListSessions() http.Handler {
	return a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Context().Value(personKey{}).(caller)
		rows, err := a.sessions.List(r.Context(), c.user, a.now())
		if err != nil {
			a.log.Error("list the sessions of a person", "error", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		out := agentapi.Sessions{Sessions: make([]agentapi.Session, 0, len(rows))}
		for _, s := range rows {
			line := agentapi.Session{
				ID:        s.ID,
				Kind:      string(s.Kind),
				Label:     s.Label,
				Client:    s.Client,
				CreatedAt: s.Created,
				ExpiresAt: s.Expires,
				Current:   s.Hash == c.hash,
			}
			if !s.LastUsed.IsZero() {
				used := s.LastUsed
				line.LastUsedAt = &used
			}
			out.Sessions = append(out.Sessions, line)
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// EndSession is DELETE /api/sessions/{id}: it ends one session of the
// person's and answers 204, or 404 not_found when the person has none by
// that id. Ending the request's own session clears its cookie, as a logout
// does.
func (a *Auth) EndSession() http.Handler {
	return a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Context().Value(personKey{}).(caller)
		id := strings.ToLower(r.PathValue("id"))
		if !publicID.MatchString(id) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		hash, found, err := a.sessions.DeleteID(r.Context(), c.user, id)
		switch {
		case err != nil:
			a.log.Error("end a session of a person", "error", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable")
			return
		case !found:
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		a.forget(hash)
		if hash == c.hash && c.kind == KindSite {
			clearCookie(w, SessionCookie)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
