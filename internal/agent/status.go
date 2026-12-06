// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/keys"
)

// status answers GET status: the person, the free meters, each key with
// what framy's runs on it cost since it was saved and, for OpenRouter,
// what it may still spend, the files framy keeps, and the payer a run
// takes when it names none. What framy does not count here is left out,
// never shown as zero.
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
	out := agentapi.Status{UserID: user, Name: acct.Name, Connections: []agentapi.Connection{}, Pay: agentapi.PayAuto}
	if acct.Stored {
		files, bytes := acct.Files, acct.Bytes
		out.Files, out.Bytes = &files, &bytes
	}
	if a.cfg.Allowance != nil {
		u, err := a.cfg.Allowance.Usage(ctx, user)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		images, videos := meterJSON(u.Images), meterJSON(u.Videos)
		out.FreeImages, out.FreeVideos = &images, &videos
	}
	for _, c := range acct.Connections {
		sp := acct.Spent[c.Provider]
		conn := agentapi.Connection{
			Provider: c.Provider, Region: c.Region, Last4: c.Last4, Status: string(c.Status),
			SpentUSD: dollars(sp.USD), Spent30d: dollars(sp.Last30DaysUSD), LeftUSD: a.leftOn(ctx, user, c),
		}
		if c.Capabilities != nil {
			conn.Capabilities = &agentapi.Capabilities{
				Tier:         c.Capabilities.Tier,
				ImageVideo:   c.Capabilities.ImageVideo,
				IVC:          c.Capabilities.IVC,
				CreditsUsed:  c.Capabilities.CreditsUsed,
				CreditsLimit: c.Capabilities.CreditsLimit,
			}
		}
		out.Connections = append(out.Connections, conn)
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

// leftOn is what the person's OpenRouter key may still spend, as
// OpenRouter tells the key itself, kept for Config.LeftTTL; nil for
// another provider, a key OpenRouter refused, a key nothing bounds, and
// when OpenRouter could not be asked. Asking sends the person's key to
// OpenRouter (docs/agents.md, Paying).
func (a *API) leftOn(ctx context.Context, user int64, c keys.Connection) *float64 {
	if a.cfg.Left == nil || c.Provider != catalog.OpenRouter || c.Status == keys.Invalid {
		return nil
	}
	k := leftKey{user: user, provider: c.Provider, last4: c.Last4}
	now := a.cfg.Now()
	if e, ok := a.left.get(k, now, a.cfg.LeftTTL); ok {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	usd, bounded, err := a.cfg.Left.Left(ctx, user, c.Provider)
	if err != nil {
		if ctx.Err() == nil {
			// The answer is left out for a while either way, so a status
			// asked again and again does not ask OpenRouter each time.
			a.left.put(k, nil, now, a.cfg.LeftTTL)
		}
		a.log.Warn("ask what a key may still spend", "provider", c.Provider, "error", err)
		return nil
	}
	var out *float64
	if bounded {
		x := dollars(usd)
		out = &x
	}
	a.left.put(k, out, now, a.cfg.LeftTTL)
	return out
}

// leftCache keeps what keys may still spend, a key by its person,
// provider and last four, so a key replaced is asked anew.
type leftCache struct {
	mu   sync.Mutex
	keys map[leftKey]leftEntry
}

type leftKey struct {
	user     int64
	provider string
	last4    string
}

type leftEntry struct {
	usd *float64
	at  time.Time
}

func (c *leftCache) get(k leftKey, now time.Time, ttl time.Duration) (*float64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.keys[k]
	if !ok || now.Sub(e.at) >= ttl {
		return nil, false
	}
	return e.usd, true
}

func (c *leftCache) put(k leftKey, usd *float64, now time.Time, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys == nil {
		c.keys = map[leftKey]leftEntry{}
	}
	for old, e := range c.keys {
		// What has expired goes, so the cache holds only the keys asked
		// within the TTL.
		if now.Sub(e.at) >= ttl {
			delete(c.keys, old)
		}
	}
	c.keys[k] = leftEntry{usd: usd, at: now}
}
