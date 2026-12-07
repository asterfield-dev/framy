// SPDX-License-Identifier: Apache-2.0
package main

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/providers/fal"
	"github.com/asterfield-dev/framy/internal/web"
)

// falCallbacks is the fal_webhook the adapter puts on every request. It
// shares the path secret with OpenRouter's callbacks: fal's MAC is taken
// over its own prefix (framy/hooks/fal/v1:), so a path of one provider is
// never valid for the other. Without the public address and the secret it
// is off, and the 30 s poll finishes every run.
func falCallbacks(h config.Hooks) fal.Callbacks {
	if !h.Enabled() {
		return fal.Callbacks{}
	}
	return fal.Callbacks{PublicURL: h.PublicURL, Secret: []byte(h.PathSecret)}
}

// mountFalHook registers fal's webhook on the public server. The route is
// under /hooks/, so it takes a cross-site POST, is counted in the hook rate
// class and answers no-store. Every delivery is checked against fal's own
// Ed25519 keys, whoever's key paid, and the hook does no work of its own: it
// brings the job's next poll forward through the queue.
func mountFalHook(site *web.Server, cfg config.Hooks, pool *pgxpool.Pool, queue *jobs.Queue, log *slog.Logger) {
	if !cfg.Enabled() {
		log.Info("fal.ai callbacks are off: set an https SITE_URL and HOOK_PATH_SECRET; runs are still finished by the 30 s poll")
		return
	}
	// A delivery carries the run's result, which is links (no request asks
	// for sync_mode), so 64 KiB is ample; a larger one is refused and the
	// poll finishes the run.
	site.Handle(fal.HookPattern, &fal.Hook{
		Callbacks:  falCallbacks(cfg),
		Deliveries: &fal.HookStore{Pool: pool, Wake: queue.PollNowTx},
		Keys:       &fal.JWKS{URL: fal.DefaultJWKSURL},
		Log:        log.With("component", "fal-hook"),
	}, web.Body(64<<10))
}
