// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"net/http"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// agentRoutes matches a request against agentapi.CLIRoutes, the only routes
// a CLI's token reaches (docs/agents.md, What a token reaches), as the
// server's own mux would. Every other route answers a CLI's token 403
// not_for_agents: the token lives for months in a file any process of the
// agent can read, so it must not reach the person's keys, the account, the
// other sessions or the answer to another device's code.
var agentRoutes = func() *http.ServeMux {
	m := http.NewServeMux()
	for _, p := range agentapi.CLIRoutes {
		m.Handle(p, http.NotFoundHandler())
	}
	return m
}()

// agentRoute reports whether a CLI's token may be used on the request's
// route.
func agentRoute(r *http.Request) bool {
	_, pattern := agentRoutes.Handler(r)
	return pattern != ""
}

// Gate is web.Config.Refuse: a request that carries a CLI's token, or what
// has its form, on a route outside agentapi.CLIRoutes is answered 403
// not_for_agents before its route sees it. Any other request goes on.
// Person and Require take such a token outside those routes for nobody, as
// nobody, so a server built without the gate does not open those routes.
func Gate(w http.ResponseWriter, r *http.Request) bool {
	tok, present := bearer(r)
	if !present || !isCLIToken(tok) || agentRoute(r) {
		return false
	}
	writeJSON(w, http.StatusForbidden, agentapi.Error{
		Code:    agentapi.ErrNotForAgents,
		Message: "a token of the framy CLI cannot be used here; this is for the person, on the site",
	})
	return true
}
