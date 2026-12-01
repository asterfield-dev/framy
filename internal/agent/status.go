// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"net/http"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/free"
)

// status answers GET status: the person, the free meters, each key with
// what framy's runs on it cost, the files framy keeps, and the payer a run
// takes when it names none. What is left on a key (left_usd) is not read:
// see docs/agents.md, Paying.
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	ctx := r.Context()
	acct, err := a.cfg.Jobs.AccountOf(r, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	p, err := a.payerOf(ctx, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := agentapi.Status{
		UserID: user, Name: acct.Name, Connections: []agentapi.Connection{},
		Files: acct.Files, Bytes: acct.Bytes, Pay: agentapi.PayAuto,
	}
	if p.usage != nil {
		out.FreeImages, out.FreeVideos = meterJSON(p.usage.Images), meterJSON(p.usage.Videos)
	}
	for _, c := range acct.Connections {
		sp := acct.Spent[c.Provider]
		out.Connections = append(out.Connections, agentapi.Connection{
			Provider: c.Provider, Last4: c.Last4, Status: string(c.Status),
			SpentUSD: dollars(sp.USD), Spent30d: dollars(sp.Last30DaysUSD),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func meterJSON(m free.Meter) agentapi.Meter {
	out := agentapi.Meter{Used: m.Used, Limit: m.Limit, Left: m.Left(), WindowSeconds: int64(m.Window.Seconds())}
	if !m.FreesAt.IsZero() {
		at := m.FreesAt.UTC()
		out.FreesAt = &at
	}
	return out
}
