// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// Once sends a request that starts something, a run that may cost money,
// with an Idempotency-Key. The key is kept for agentapi.IdempotencyKeyLife
// when the outcome is unknown: no answer, a reset, a timeout, an
// interrupted command, a 5xx, or a 2xx whose body could not be read, after
// any of which the server may have started it. It is kept under a hash of
// the server, the person's token, the route and the body, so the same
// command run again within that time sends the same key, and the server
// answers with the run the first one started instead of starting another.
// Any read 2xx or 4xx forgets it: the same command run again on purpose
// starts a new run. An error before anything was sent leaves a kept key as
// it is. When the key of an unknown outcome cannot be kept, Once says so in
// x.keyLost, and the hint after exit 6 is framy jobs --running instead of
// the command. framy again keeps its key by the command (OnceBy); framy
// vary draws new seeds each time, so its requests, and so its keys, are new
// each time, and it is not Repeat.
func (x *Exec) Once(ctx context.Context, c *client.Client, req client.Request, out any) error {
	return x.OnceBy(ctx, c, req, req.Body, out)
}

// OnceBy is Once with the key kept under same in place of the request's
// body: what makes two runs of a command the same. A run's body names its
// inputs by the ids of files uploaded just before it, new each time, so a
// run keeps its key by the command as the agent wrote it instead: its
// files by path, size and time of change.
func (x *Exec) OnceBy(ctx context.Context, c *client.Client, req client.Request, same any, out any) error {
	dir, hash, derr := x.keyOf(c.Base(), req, same)
	now := x.Env.Now()
	key, made, kept := "", now, false
	if dir != "" {
		key, made, kept = config.KeptKey(dir, hash, now, agentapi.IdempotencyKeyLife)
	}
	if !kept {
		key, made = client.NewKey(), now
	}
	if req.Header == nil {
		req.Header = http.Header{}
	} else {
		req.Header = req.Header.Clone()
	}
	req.Header.Set("Idempotency-Key", key)
	err := c.Do(ctx, req, out)
	switch {
	case outcomeUnknown(err):
		switch {
		case kept:
		case dir == "":
			x.keyLost = fmt.Sprintf("the Idempotency-Key could not be kept, as framy has no cache folder (%v)", derr)
		default:
			if kerr := config.KeepKey(dir, hash, key, made); kerr != nil {
				x.keyLost = fmt.Sprintf("the Idempotency-Key could not be kept in %s (%v)", dir, kerr)
			}
		}
	case kept && answered(err):
		_ = config.ForgetKey(dir, hash)
	}
	return err
}

// answered says an answer to the request was read, so its outcome is
// known, whatever it was.
func answered(err error) bool {
	var ce *client.Error
	return err == nil || errors.As(err, &ce) && ce.Status > 0
}

// outcomeUnknown says no answer to the request was read, so the server may
// have started it: no answer, a reset or a timeout (network), the command
// stopped while it was sent (interrupted), a 5xx, or a 2xx whose body could
// not be read. An error before anything was sent, a 3xx or a 4xx is not.
func outcomeUnknown(err error) bool {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return false
	}
	switch {
	case ce.Status >= 500:
		return true
	case ce.Status == 0:
		return ce.Code == agentapi.ErrNetwork || ce.Code == agentapi.ErrInterrupted
	default:
		return ce.Status < 300 && ce.Code == agentapi.ErrBadResponse
	}
}

// keyOf is the keys folder and the hash of req with same in place of its
// body; no folder, and why, when framy has no cache folder.
func (x *Exec) keyOf(server string, req client.Request, same any) (dir, hash string, err error) {
	body, _ := json.Marshal(same)
	tok := sha256.Sum256([]byte(x.authState().token))
	h := sha256.New()
	for _, part := range [][]byte{[]byte(server), tok[:], []byte(req.Method), []byte(req.Path), []byte(req.Query.Encode()), body} {
		h.Write(part)
		h.Write([]byte{0})
	}
	p, err := x.Paths()
	if err != nil {
		return "", "", err
	}
	return p.Keys(), hex.EncodeToString(h.Sum(nil)), nil
}

// runRecord is where a run of a command keeps what outlives the command:
// its Idempotency-Key, kept while the outcome is unknown, and what its last
// dry run showed. Both live under the hash of POST runs with what makes two
// runs of the command the same (sameRun). A CLI without a cache folder
// keeps neither, and its record is the zero one.
type runRecord struct {
	keys, shown, hash string
}

func (x *Exec) runRecord(c *client.Client, req client.Request, same any) runRecord {
	dir, hash, err := x.keyOf(c.Base(), req, same)
	if err != nil || dir == "" {
		return runRecord{}
	}
	p, err := x.Paths()
	if err != nil {
		return runRecord{}
	}
	return runRecord{keys: dir, shown: p.Shown(), hash: hash}
}

// keptKey says the key of an unknown outcome is kept for the run, and when
// it was made: a run of the command may have started then.
func (r runRecord) keptKey(now time.Time) (time.Time, bool) {
	if r.hash == "" {
		return time.Time{}, false
	}
	_, made, ok := config.KeptKey(r.keys, r.hash, now, agentapi.IdempotencyKeyLife)
	return made, ok
}

// keepShown keeps what a dry run showed, for agentapi.IdempotencyKeyLife.
func (r runRecord) keepShown(s agentapi.Shown, now time.Time) {
	if r.hash != "" {
		_ = config.KeepShown(r.shown, r.hash, s, now)
	}
}

// keptShown is what the last dry run of the command showed, and when.
func (r runRecord) keptShown(now time.Time) (agentapi.Shown, time.Time, bool) {
	var s agentapi.Shown
	if r.hash == "" {
		return s, time.Time{}, false
	}
	made, ok := config.KeptShown(r.shown, r.hash, now, agentapi.IdempotencyKeyLife, &s)
	return s, made, ok
}

// forgetShown forgets what the dry run showed, once the run it showed
// started.
func (r runRecord) forgetShown() {
	if r.hash != "" {
		_ = config.ForgetKey(r.shown, r.hash)
	}
}
